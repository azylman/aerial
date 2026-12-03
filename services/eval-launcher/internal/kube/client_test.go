package kube_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/azylman/aerial/services/eval-launcher/internal/kube"
	"github.com/azylman/aerial/services/eval-launcher/internal/model"
)

func TestK8sClient_Lifecycle(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cs := fake.NewClientset()
	client := kube.NewK8sClient(cs, testTemplateConfig(), nil)

	req := model.RunRequest{
		RunID:          "lifecycle-01",
		Engine:         "agy",
		Mode:           "control",
		Spec:           "evals/specs/pulse/requirements.md",
		TimeoutSeconds: 600,
	}

	created, err := client.CreateRun(ctx, req)
	require.NoError(t, err, "CreateRun()")
	require.Equal(t, "eval-lifecycle-01", created.JobName, "unexpected created status: %+v", created)
	require.Equal(t, "Pending", created.Phase, "unexpected created status: %+v", created)
	require.Equal(t, "/artifacts/lifecycle-01/agy-control", created.ArtifactsDir, "ArtifactsDir")

	// Duplicate CreateRun must return ErrAlreadyExists.
	_, dupErr := client.CreateRun(ctx, req)
	require.ErrorIs(t, dupErr, kube.ErrAlreadyExists, "duplicate CreateRun()")

	// Seed a pod for the Job and verify GetRun finds it.
	pod := &corev1.Pod{}
	pod.Name = "eval-lifecycle-01-abcde"
	pod.Namespace = "aerial"
	pod.Labels = map[string]string{"job-name": "eval-lifecycle-01"}
	_, err = cs.CoreV1().Pods("aerial").Create(ctx, pod, metav1.CreateOptions{})
	require.NoError(t, err, "seed pod")

	got, err := client.GetRun(ctx, "lifecycle-01", 1000)
	require.NoError(t, err, "GetRun()")
	require.Equal(t, "eval-lifecycle-01-abcde", got.PodName, "PodName")
	require.Equal(t, "fake logs", got.LogTail, "LogTail")
	assertPodLogAction(t, cs.Actions(), "runner", 500, false)

	require.NoError(t, client.DeleteRun(ctx, "lifecycle-01"), "DeleteRun()")

	_, err = client.GetRun(ctx, "lifecycle-01", 0)
	require.ErrorIs(t, err, kube.ErrNotFound, "GetRun() after delete")
	require.ErrorIs(t, client.DeleteRun(ctx, "lifecycle-01"), kube.ErrNotFound, "DeleteRun() missing")
}

func assertPodLogAction(t *testing.T, actions []k8stesting.Action, wantContainer string, wantTailLines int64, wantPrevious bool) {
	t.Helper()
	for _, action := range actions {
		if action.GetResource().Resource != "pods" || action.GetSubresource() != "log" {
			continue
		}
		genAction, ok := action.(k8stesting.GenericAction)
		require.True(t, ok, "unexpected pods/log action type %T", action)
		opts, ok := genAction.GetValue().(*corev1.PodLogOptions)
		require.True(t, ok, "unexpected pods/log options type %T", genAction.GetValue())
		require.Equal(t, wantContainer, opts.Container, "PodLogOptions.Container")
		require.NotNil(t, opts.TailLines, "PodLogOptions.TailLines")
		require.Equal(t, wantTailLines, *opts.TailLines, "PodLogOptions.TailLines")
		require.Equal(t, wantPrevious, opts.Previous, "PodLogOptions.Previous")
		return
	}
	require.FailNow(t, "expected pods/log action to be recorded")
}

func TestK8sClient_PhasesAndValidation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cs := fake.NewClientset()
	client := kube.NewK8sClient(cs, testTemplateConfig(), nil)

	_, err := client.CreateRun(ctx, model.RunRequest{RunID: "INVALID"})
	require.Error(t, err, "CreateRun invalid req")
	_, err = client.GetRun(ctx, "INVALID", 0)
	require.Error(t, err, "GetRun invalid id")
	require.Error(t, client.DeleteRun(ctx, "INVALID"), "DeleteRun invalid id")
	_, err = kube.NewInClusterClient(kube.JobTemplateConfig{}, nil)
	require.Error(t, err, "NewInClusterClient invalid config")
	_, err = kube.NewInClusterClient(testTemplateConfig(), nil)
	require.Error(t, err, "NewInClusterClient outside cluster")

	startTime := metav1.NewTime(time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC))
	compTime := metav1.NewTime(time.Date(2026, 5, 1, 10, 15, 0, 0, time.UTC))
	wantStart := startTime.UTC()
	wantComp := compTime.UTC()
	tests := []struct {
		name            string
		runID           string
		status          batchv1.JobStatus
		wantPhase       string
		wantStartedAt   *time.Time
		wantCompletedAt *time.Time
	}{
		{
			name:          "running via active",
			runID:         "phase-run",
			status:        batchv1.JobStatus{Active: 1, StartTime: &startTime},
			wantPhase:     "Running",
			wantStartedAt: &wantStart,
		},
		{
			name:            "succeeded via condition",
			runID:           "phase-ok-cond",
			status:          batchv1.JobStatus{StartTime: &startTime, CompletionTime: &compTime, Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}},
			wantPhase:       "Succeeded",
			wantStartedAt:   &wantStart,
			wantCompletedAt: &wantComp,
		},
		{
			name:      "failed via condition",
			runID:     "phase-fail-cond",
			status:    batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}}},
			wantPhase: "Failed",
		},
		{
			name:      "succeeded via counter",
			runID:     "phase-ok-cnt",
			status:    batchv1.JobStatus{Succeeded: 1},
			wantPhase: "Succeeded",
		},
		{
			name:      "failed via counter",
			runID:     "phase-fail-cnt",
			status:    batchv1.JobStatus{Failed: 1},
			wantPhase: "Failed",
		},
	}

	for _, tc := range tests {
		job := &batchv1.Job{Status: tc.status}
		job.Name = kube.JobName(tc.runID)
		job.Namespace = "aerial"
		job.Labels = map[string]string{
			"aerial.dev/eval-run-id": tc.runID,
			"aerial.dev/eval-engine": "claude",
			"aerial.dev/eval-mode":   "control",
		}
		_, err := cs.BatchV1().Jobs("aerial").Create(ctx, job, metav1.CreateOptions{})
		require.NoError(t, err, "seed job %s", tc.runID)
		got, err := client.GetRun(ctx, tc.runID, 0)
		require.NoError(t, err, "GetRun(%s)", tc.runID)
		require.Equal(t, tc.wantPhase, got.Phase, "GetRun(%s).Phase", tc.runID)
		requireTimePtr(t, tc.wantStartedAt, got.StartedAt, "GetRun(%s).StartedAt", tc.runID)
		requireTimePtr(t, tc.wantCompletedAt, got.CompletedAt, "GetRun(%s).CompletedAt", tc.runID)
	}
}

func TestK8sClient_PodPhasesAndInitLogs(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cs := fake.NewClientset()
	client := kube.NewK8sClient(cs, testTemplateConfig(), nil)

	tests := []struct {
		name          string
		runID         string
		jobStatus     batchv1.JobStatus
		pod           corev1.Pod
		tailLines     int
		wantPhase     string
		wantMessage   string
		wantLogTarget string
		wantPrevious  bool
	}{
		{
			name:      "running with running pod",
			runID:     "phase-run-pod",
			jobStatus: batchv1.JobStatus{Active: 1},
			pod:       corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodRunning}},
			wantPhase: "Running",
		},
		{
			name:      "pending pod masks active job",
			runID:     "phase-pending-pod",
			jobStatus: batchv1.JobStatus{Active: 1},
			pod:       corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodPending, InitContainerStatuses: []corev1.ContainerStatus{{Name: "git-sync", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "PodInitializing"}}}}}},
			wantPhase: "Pending",
		},
		{
			name:      "main container image pull backoff truncates long message",
			runID:     "phase-main-imgpull",
			jobStatus: batchv1.JobStatus{Active: 1},
			pod: corev1.Pod{Status: corev1.PodStatus{
				Phase: corev1.PodPending,
				ContainerStatuses: []corev1.ContainerStatus{{
					Name:  "runner",
					State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: strings.Repeat("x", 300)}},
				}},
			}},
			wantPhase:   "Failed",
			wantMessage: "runner: ImagePullBackOff: " + strings.Repeat("x", 227) + "...",
		},
		{
			name:      "init container crashloop fails and tails previous init logs",
			runID:     "phase-init-crash",
			jobStatus: batchv1.JobStatus{Active: 1},
			pod: corev1.Pod{Status: corev1.PodStatus{
				Phase: corev1.PodPending,
				InitContainerStatuses: []corev1.ContainerStatus{{
					Name:         "postgres",
					RestartCount: 3,
					State:        corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff", Message: "back-off 40s restarting failed container=postgres"}},
				}},
			}},
			tailLines:     50,
			wantPhase:     "Failed",
			wantMessage:   "postgres: CrashLoopBackOff: back-off 40s restarting failed container=postgres",
			wantLogTarget: "postgres",
			wantPrevious:  true,
		},
		{
			name:      "one-shot init container terminated non-zero surfaces failure and tails logs",
			runID:     "phase-init-term",
			jobStatus: batchv1.JobStatus{Failed: 1},
			pod: corev1.Pod{Status: corev1.PodStatus{
				Phase: corev1.PodFailed,
				InitContainerStatuses: []corev1.ContainerStatus{{
					Name:  "git-sync-aerial",
					State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 128, Reason: "Error", Message: "authentication failed"}},
				}},
			}},
			tailLines:     50,
			wantPhase:     "Failed",
			wantMessage:   "git-sync-aerial: Error (exit 128): authentication failed",
			wantLogTarget: "git-sync-aerial",
			wantPrevious:  false,
		},
		{
			name:      "started runner keeps runner log tail despite sidecar crash",
			runID:     "phase-runner-started",
			jobStatus: batchv1.JobStatus{Active: 1},
			pod: corev1.Pod{Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				InitContainerStatuses: []corev1.ContainerStatus{{
					Name:         "restate",
					RestartCount: 1,
					State:        corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
				}},
				ContainerStatuses: []corev1.ContainerStatus{{
					Name:  "runner",
					State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
				}},
			}},
			tailLines:     50,
			wantPhase:     "Failed",
			wantMessage:   "restate: CrashLoopBackOff",
			wantLogTarget: "runner",
			wantPrevious:  false,
		},
	}

	for _, tc := range tests {
		job := &batchv1.Job{Status: tc.jobStatus}
		job.Name = kube.JobName(tc.runID)
		job.Namespace = "aerial"
		job.Labels = map[string]string{
			"aerial.dev/eval-run-id": tc.runID,
			"aerial.dev/eval-engine": "claude",
			"aerial.dev/eval-mode":   "control",
		}
		_, err := cs.BatchV1().Jobs("aerial").Create(ctx, job, metav1.CreateOptions{})
		require.NoError(t, err, "seed job %s", tc.runID)
		pod := tc.pod.DeepCopy()
		pod.Name = job.Name + "-pod"
		pod.Namespace = "aerial"
		pod.Labels = map[string]string{"job-name": job.Name}
		_, err = cs.CoreV1().Pods("aerial").Create(ctx, pod, metav1.CreateOptions{})
		require.NoError(t, err, "seed pod %s", tc.runID)
		cs.ClearActions()
		got, err := client.GetRun(ctx, tc.runID, tc.tailLines)
		require.NoError(t, err, "GetRun(%s)", tc.runID)
		require.Equal(t, tc.wantPhase, got.Phase, "GetRun(%s).Phase", tc.runID)
		require.Equal(t, tc.wantMessage, got.Message, "GetRun(%s).Message", tc.runID)
		if tc.wantLogTarget != "" {
			require.Equal(t, "fake logs", got.LogTail, "GetRun(%s).LogTail", tc.runID)
			assertPodLogAction(t, cs.Actions(), tc.wantLogTarget, int64(tc.tailLines), tc.wantPrevious)
		}
	}
}

func TestK8sClient_APIErrors(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cs := fake.NewClientset()
	cs.PrependReactor("*", "jobs", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("apiserver down")
	})
	client := kube.NewK8sClient(cs, testTemplateConfig(), nil)

	req := model.RunRequest{
		RunID:          "err-01",
		Engine:         "agy",
		Mode:           "control",
		Spec:           "evals/specs/pulse/requirements.md",
		TimeoutSeconds: 600,
	}
	_, err := client.CreateRun(ctx, req)
	require.Error(t, err, "CreateRun()")
	_, err = client.GetRun(ctx, "err-01", 0)
	require.Error(t, err, "GetRun()")
	require.Error(t, client.DeleteRun(ctx, "err-01"), "DeleteRun()")
}

// requireTimePtr asserts got matches want, where both nil means equal and
// non-nil values must denote the same instant.
func requireTimePtr(t *testing.T, want, got *time.Time, msgAndArgs ...any) {
	t.Helper()
	if want == nil {
		require.Nil(t, got, msgAndArgs...)
		return
	}
	require.NotNil(t, got, msgAndArgs...)
	require.WithinDuration(t, *want, *got, 0, msgAndArgs...)
}
