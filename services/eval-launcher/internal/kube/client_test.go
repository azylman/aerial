package kube_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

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
	if err != nil {
		t.Fatalf("CreateRun() error: %v", err)
	}
	if created.JobName != "eval-lifecycle-01" || created.Phase != "Pending" {
		t.Fatalf("unexpected created status: %+v", created)
	}
	if created.ArtifactsDir != "/artifacts/lifecycle-01/agy-control" {
		t.Fatalf("ArtifactsDir = %q, want /artifacts/lifecycle-01/agy-control", created.ArtifactsDir)
	}

	// Duplicate CreateRun must return ErrAlreadyExists.
	if _, dupErr := client.CreateRun(ctx, req); !errors.Is(dupErr, kube.ErrAlreadyExists) {
		t.Fatalf("duplicate CreateRun() error = %v, want ErrAlreadyExists", dupErr)
	}

	// Seed a pod for the Job and verify GetRun finds it.
	pod := &corev1.Pod{}
	pod.Name = "eval-lifecycle-01-abcde"
	pod.Namespace = "aerial"
	pod.Labels = map[string]string{"job-name": "eval-lifecycle-01"}
	_, err = cs.CoreV1().Pods("aerial").Create(ctx, pod, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("seed pod: %v", err)
	}

	got, err := client.GetRun(ctx, "lifecycle-01", 1000)
	if err != nil {
		t.Fatalf("GetRun() error: %v", err)
	}
	if got.PodName != "eval-lifecycle-01-abcde" {
		t.Fatalf("PodName = %q, want eval-lifecycle-01-abcde", got.PodName)
	}
	if got.LogTail != "fake logs" {
		t.Fatalf("LogTail = %q, want %q", got.LogTail, "fake logs")
	}
	assertPodLogAction(t, cs.Actions(), "runner", 500, false)

	if err := client.DeleteRun(ctx, "lifecycle-01"); err != nil {
		t.Fatalf("DeleteRun() error: %v", err)
	}

	if _, err := client.GetRun(ctx, "lifecycle-01", 0); !errors.Is(err, kube.ErrNotFound) {
		t.Fatalf("GetRun() after delete error = %v, want ErrNotFound", err)
	}
	if err := client.DeleteRun(ctx, "lifecycle-01"); !errors.Is(err, kube.ErrNotFound) {
		t.Fatalf("DeleteRun() missing error = %v, want ErrNotFound", err)
	}
}

func assertPodLogAction(t *testing.T, actions []k8stesting.Action, wantContainer string, wantTailLines int64, wantPrevious bool) {
	t.Helper()
	for _, action := range actions {
		if action.GetResource().Resource != "pods" || action.GetSubresource() != "log" {
			continue
		}
		genAction, ok := action.(k8stesting.GenericAction)
		if !ok {
			t.Fatalf("unexpected pods/log action type %T", action)
		}
		opts, ok := genAction.GetValue().(*corev1.PodLogOptions)
		if !ok {
			t.Fatalf("unexpected pods/log options type %T", genAction.GetValue())
		}
		if opts.Container != wantContainer {
			t.Fatalf("PodLogOptions.Container = %q, want %s", opts.Container, wantContainer)
		}
		if opts.TailLines == nil || *opts.TailLines != wantTailLines {
			t.Fatalf("PodLogOptions.TailLines = %v, want %d", opts.TailLines, wantTailLines)
		}
		if opts.Previous != wantPrevious {
			t.Fatalf("PodLogOptions.Previous = %v, want %v", opts.Previous, wantPrevious)
		}
		return
	}
	t.Fatalf("expected pods/log action to be recorded")
}

func TestK8sClient_PhasesAndValidation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cs := fake.NewClientset()
	client := kube.NewK8sClient(cs, testTemplateConfig(), nil)

	if _, err := client.CreateRun(ctx, model.RunRequest{RunID: "INVALID"}); err == nil {
		t.Fatalf("CreateRun invalid req = nil, want error")
	}
	if _, err := client.GetRun(ctx, "INVALID", 0); err == nil {
		t.Fatalf("GetRun invalid id = nil, want error")
	}
	if err := client.DeleteRun(ctx, "INVALID"); err == nil {
		t.Fatalf("DeleteRun invalid id = nil, want error")
	}
	if _, err := kube.NewInClusterClient(kube.JobTemplateConfig{}, nil); err == nil {
		t.Fatalf("NewInClusterClient invalid config = nil, want error")
	}
	if _, err := kube.NewInClusterClient(testTemplateConfig(), nil); err == nil {
		t.Fatalf("NewInClusterClient outside cluster = nil, want error")
	}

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
		if _, err := cs.BatchV1().Jobs("aerial").Create(ctx, job, metav1.CreateOptions{}); err != nil {
			t.Fatalf("seed job %s: %v", tc.runID, err)
		}
		got, err := client.GetRun(ctx, tc.runID, 0)
		if err != nil {
			t.Fatalf("GetRun(%s) error: %v", tc.runID, err)
		}
		if got.Phase != tc.wantPhase {
			t.Fatalf("GetRun(%s).Phase = %q, want %q", tc.runID, got.Phase, tc.wantPhase)
		}
		if (got.StartedAt == nil) != (tc.wantStartedAt == nil) || (got.StartedAt != nil && !got.StartedAt.Equal(*tc.wantStartedAt)) {
			t.Fatalf("GetRun(%s).StartedAt = %v, want %v", tc.runID, got.StartedAt, tc.wantStartedAt)
		}
		if (got.CompletedAt == nil) != (tc.wantCompletedAt == nil) || (got.CompletedAt != nil && !got.CompletedAt.Equal(*tc.wantCompletedAt)) {
			t.Fatalf("GetRun(%s).CompletedAt = %v, want %v", tc.runID, got.CompletedAt, tc.wantCompletedAt)
		}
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
		if _, err := cs.BatchV1().Jobs("aerial").Create(ctx, job, metav1.CreateOptions{}); err != nil {
			t.Fatalf("seed job %s: %v", tc.runID, err)
		}
		pod := tc.pod.DeepCopy()
		pod.Name = job.Name + "-pod"
		pod.Namespace = "aerial"
		pod.Labels = map[string]string{"job-name": job.Name}
		if _, err := cs.CoreV1().Pods("aerial").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
			t.Fatalf("seed pod %s: %v", tc.runID, err)
		}
		cs.ClearActions()
		got, err := client.GetRun(ctx, tc.runID, tc.tailLines)
		if err != nil {
			t.Fatalf("GetRun(%s) error: %v", tc.runID, err)
		}
		if got.Phase != tc.wantPhase || got.Message != tc.wantMessage {
			t.Fatalf("GetRun(%s) = (phase=%q, msg=%q), want (%q, %q)", tc.runID, got.Phase, got.Message, tc.wantPhase, tc.wantMessage)
		}
		if tc.wantLogTarget != "" {
			if got.LogTail != "fake logs" {
				t.Fatalf("GetRun(%s).LogTail = %q, want %q", tc.runID, got.LogTail, "fake logs")
			}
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
	if _, err := client.CreateRun(ctx, req); err == nil {
		t.Fatalf("CreateRun() = nil, want error")
	}
	if _, err := client.GetRun(ctx, "err-01", 0); err == nil {
		t.Fatalf("GetRun() = nil, want error")
	}
	if err := client.DeleteRun(ctx, "err-01"); err == nil {
		t.Fatalf("DeleteRun() = nil, want error")
	}
}
