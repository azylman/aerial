package kube_test

import (
	"context"
	"errors"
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
	client := kube.NewK8sClient(cs, testTemplateConfig())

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

	got, err := client.GetRun(ctx, "lifecycle-01", 50)
	if err != nil {
		t.Fatalf("GetRun() error: %v", err)
	}
	if got.PodName != "eval-lifecycle-01-abcde" {
		t.Fatalf("PodName = %q, want eval-lifecycle-01-abcde", got.PodName)
	}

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

func TestK8sClient_PhasesAndValidation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cs := fake.NewClientset()
	client := kube.NewK8sClient(cs, testTemplateConfig())

	if _, err := client.CreateRun(ctx, model.RunRequest{RunID: "INVALID"}); err == nil {
		t.Fatalf("CreateRun invalid req = nil, want error")
	}
	if _, err := client.GetRun(ctx, "INVALID", 0); err == nil {
		t.Fatalf("GetRun invalid id = nil, want error")
	}
	if err := client.DeleteRun(ctx, "INVALID"); err == nil {
		t.Fatalf("DeleteRun invalid id = nil, want error")
	}
	if _, err := kube.NewInClusterClient(kube.JobTemplateConfig{}); err == nil {
		t.Fatalf("NewInClusterClient invalid config = nil, want error")
	}
	if _, err := kube.NewInClusterClient(testTemplateConfig()); err == nil {
		t.Fatalf("NewInClusterClient outside cluster = nil, want error")
	}

	now := metav1.NewTime(time.Now().UTC())
	tests := []struct {
		name      string
		runID     string
		status    batchv1.JobStatus
		wantPhase string
	}{
		{
			name:      "running via active",
			runID:     "phase-run",
			status:    batchv1.JobStatus{Active: 1, StartTime: &now},
			wantPhase: "Running",
		},
		{
			name:      "succeeded via condition",
			runID:     "phase-ok-cond",
			status:    batchv1.JobStatus{StartTime: &now, CompletionTime: &now, Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}},
			wantPhase: "Succeeded",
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
		got, err := client.GetRun(ctx, tc.runID, 1000)
		if err != nil {
			t.Fatalf("GetRun(%s) error: %v", tc.runID, err)
		}
		if got.Phase != tc.wantPhase {
			t.Fatalf("GetRun(%s).Phase = %q, want %q", tc.runID, got.Phase, tc.wantPhase)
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
	client := kube.NewK8sClient(cs, testTemplateConfig())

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
