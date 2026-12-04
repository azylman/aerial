package kube_test

import (
	"context"
	"errors"
	"log/slog"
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

	"github.com/azylman/aerial/services/rrsi-evaluator/internal/kube"
	"github.com/azylman/aerial/services/rrsi-evaluator/internal/model"
)

func TestK8sClient_Lifecycle(t *testing.T) {
	t.Parallel()

	cs := fake.NewClientset()
	client := kube.NewK8sClient(cs, testConfig(), nil)

	ctx := context.Background()
	req := testReq()

	created, err := client.CreateRun(ctx, req)
	require.NoError(t, err)
	require.Equal(t, "run-01", created.RunID)
	require.Equal(t, "Pending", created.Phase)

	// Duplicate create returns ErrAlreadyExists.
	_, err = client.CreateRun(ctx, req)
	require.ErrorIs(t, err, kube.ErrAlreadyExists)

	// GetRun returns job status.
	got, err := client.GetRun(ctx, "run-01", 50)
	require.NoError(t, err)
	require.Equal(t, "rrsi-run-01", got.JobName)

	// DeleteRun succeeds.
	require.NoError(t, client.DeleteRun(ctx, "run-01"))

	// Deleting again returns ErrNotFound.
	require.ErrorIs(t, client.DeleteRun(ctx, "run-01"), kube.ErrNotFound)

	// Getting missing run returns ErrNotFound.
	_, err = client.GetRun(ctx, "run-01", 0)
	require.ErrorIs(t, err, kube.ErrNotFound)
}

func newTestJob(runID string, status batchv1.JobStatus) *batchv1.Job {
	j := &batchv1.Job{Status: status}
	j.Name = "rrsi-" + runID
	j.Namespace = "aerial"
	j.Labels = map[string]string{"aerial.dev/rrsi-run-id": runID}
	return j
}

func findPodLogOptions(actions []k8stesting.Action) *corev1.PodLogOptions {
	for _, act := range actions {
		if act.GetSubresource() != "log" {
			continue
		}
		ga, ok := act.(k8stesting.GenericAction)
		if !ok {
			continue
		}
		if opts, ok := ga.GetValue().(*corev1.PodLogOptions); ok {
			return opts
		}
	}
	return nil
}

func newTestPod(name, jobName string, status corev1.PodStatus) *corev1.Pod {
	p := &corev1.Pod{Status: status}
	p.Name = name
	p.Namespace = "aerial"
	p.Labels = map[string]string{"job-name": jobName}
	return p
}

func TestK8sClient_GetRunPhasesAndLogs(t *testing.T) {
	t.Parallel()

	now := metav1.NewTime(time.Now().UTC())
	tests := []struct {
		name             string
		job              *batchv1.Job
		pod              *corev1.Pod
		tail             int
		wantPhase        string
		wantMsg          string
		wantLogContainer string
		wantLogPrevious  bool
		wantLogTailLines int64
	}{
		{
			name: "complete condition",
			job: newTestJob("run-c", batchv1.JobStatus{
				StartTime:      &now,
				CompletionTime: &now,
				Conditions:     []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}},
			}),
			wantPhase: "Succeeded",
		},
		{
			name: "failed condition with init waiting failure",
			job: newTestJob("run-f", batchv1.JobStatus{
				Conditions: []batchv1.JobCondition{
					{Type: batchv1.JobSuspended, Status: corev1.ConditionFalse},
					{Type: batchv1.JobFailureTarget, Status: corev1.ConditionTrue},
					{Type: batchv1.JobFailed, Status: corev1.ConditionTrue},
				},
			}),
			pod: newTestPod("rrsi-run-f-pod", "rrsi-run-f", corev1.PodStatus{
				InitContainerStatuses: []corev1.ContainerStatus{
					{
						Name:         "git-sync-domains",
						RestartCount: 1,
						State:        corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: strings.Repeat("x", 300)}},
					},
				},
			}),
			tail:             999,
			wantPhase:        "Failed",
			wantMsg:          "git-sync-domains: ImagePullBackOff:",
			wantLogContainer: "git-sync-domains",
			wantLogPrevious:  true,
			wantLogTailLines: model.MaxLogTailLines,
		},
		{
			name:      "succeeded counter",
			job:       newTestJob("run-s", batchv1.JobStatus{Succeeded: 1}),
			wantPhase: "Succeeded",
		},
		{
			name: "failed counter",
			job:  newTestJob("run-fc", batchv1.JobStatus{Failed: 1}),
			pod: newTestPod("rrsi-run-fc-pod", "rrsi-run-fc", corev1.PodStatus{
				InitContainerStatuses: []corev1.ContainerStatus{
					{
						Name:  "init-rrsi-bin",
						State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1, Message: "copy failed"}},
					},
				},
			}),
			wantPhase: "Failed",
			wantMsg:   "init-rrsi-bin: Terminated (exit 1): copy failed",
		},
		{
			name: "pod verify waiting failure",
			job:  newTestJob("run-rw", batchv1.JobStatus{Active: 1}),
			pod: newTestPod("rrsi-run-rw-pod", "rrsi-run-rw", corev1.PodStatus{
				ContainerStatuses: []corev1.ContainerStatus{
					{Name: "verify", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ErrImagePull"}}},
				},
			}),
			wantPhase: "Failed",
			wantMsg:   "verify: ErrImagePull",
		},
		{
			name:      "pod pending",
			job:       newTestJob("run-p", batchv1.JobStatus{Active: 1}),
			pod:       newTestPod("rrsi-run-p-pod", "rrsi-run-p", corev1.PodStatus{Phase: corev1.PodPending}),
			wantPhase: "Pending",
		},
		{
			name: "running active verify",
			job:  newTestJob("run-r", batchv1.JobStatus{Active: 1}),
			pod: newTestPod("rrsi-run-r-pod", "rrsi-run-r", corev1.PodStatus{
				Phase: corev1.PodRunning,
				ContainerStatuses: []corev1.ContainerStatus{
					{Name: "other"},
					{Name: "verify", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}},
				},
			}),
			tail:             10,
			wantPhase:        "Running",
			wantLogContainer: "verify",
			wantLogPrevious:  false,
			wantLogTailLines: 10,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			objs := []runtime.Object{tc.job}
			if tc.pod != nil {
				objs = append(objs, tc.pod)
			}
			cs := fake.NewClientset(objs...)
			client := kube.NewK8sClient(cs, testConfig(), slog.New(slog.DiscardHandler))
			runID := tc.job.Labels["aerial.dev/rrsi-run-id"]
			st, err := client.GetRun(context.Background(), runID, tc.tail)
			require.NoError(t, err)
			require.Equal(t, tc.wantPhase, st.Phase)
			if tc.wantMsg != "" {
				require.Contains(t, st.Message, tc.wantMsg)
			}
			if tc.wantLogContainer != "" {
				require.Equal(t, "fake logs", st.LogTail)
				logOpts := findPodLogOptions(cs.Actions())
				require.NotNil(t, logOpts, "expected pods/log action with PodLogOptions")
				require.Equal(t, tc.wantLogContainer, logOpts.Container)
				require.Equal(t, tc.wantLogPrevious, logOpts.Previous)
				require.NotNil(t, logOpts.TailLines)
				require.Equal(t, tc.wantLogTailLines, *logOpts.TailLines)
			}
		})
	}
}

func TestK8sClient_TrialStageLogs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		job       *batchv1.Job
		pod       *corev1.Pod
		tail      int
		wantPhase string
		wantMsg   string
	}{
		{
			name: "trial running targets trial logs even while pod is Pending",
			job:  newTestJob("run-tr", batchv1.JobStatus{Active: 1}),
			pod: newTestPod("rrsi-run-tr-pod", "rrsi-run-tr", corev1.PodStatus{
				Phase: corev1.PodPending,
				InitContainerStatuses: []corev1.ContainerStatus{
					{Name: "init-domain-spec", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}}},
					{Name: "trial", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}},
				},
			}),
			tail:      10,
			wantPhase: "Running",
		},
		{
			name: "trial running ignores transient sidecar termination",
			job:  newTestJob("run-ts", batchv1.JobStatus{Active: 1}),
			pod: newTestPod("rrsi-run-ts-pod", "rrsi-run-ts", corev1.PodStatus{
				Phase: corev1.PodPending,
				InitContainerStatuses: []corev1.ContainerStatus{
					{Name: "postgres", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1, Reason: "Error"}}},
					{Name: "trial", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}},
				},
			}),
			tail:      10,
			wantPhase: "Running",
		},
		{
			name: "trial failed preferred over sidecar exit 137",
			job:  newTestJob("run-tf", batchv1.JobStatus{Failed: 1}),
			pod: newTestPod("rrsi-run-tf-pod", "rrsi-run-tf", corev1.PodStatus{
				Phase: corev1.PodFailed,
				InitContainerStatuses: []corev1.ContainerStatus{
					{Name: "postgres", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 137, Reason: "Error"}}},
					{Name: "trial", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1, Reason: "Error"}}},
				},
			}),
			tail:      20,
			wantPhase: "Failed",
			wantMsg:   "trial: Error (exit 1)",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cs := fake.NewClientset(tc.job, tc.pod)
			client := kube.NewK8sClient(cs, testConfig(), slog.New(slog.DiscardHandler))
			st, err := client.GetRun(context.Background(), tc.job.Labels["aerial.dev/rrsi-run-id"], tc.tail)
			require.NoError(t, err)
			require.Equal(t, tc.wantPhase, st.Phase)
			if tc.wantMsg != "" {
				require.Contains(t, st.Message, tc.wantMsg)
			}
			logOpts := findPodLogOptions(cs.Actions())
			require.NotNil(t, logOpts)
			require.Equal(t, "trial", logOpts.Container)
			require.False(t, logOpts.Previous)
			require.NotNil(t, logOpts.TailLines)
			require.Equal(t, int64(tc.tail), *logOpts.TailLines)
		})
	}
}

func TestK8sClient_ErrorPaths(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)

	// NewInClusterClient fails on invalid config.
	_, err := kube.NewInClusterClient(kube.JobTemplateConfig{}, logger)
	require.Error(t, err)

	// Invalid run IDs and invalid request.
	cs := fake.NewClientset()
	client := kube.NewK8sClient(cs, testConfig(), logger)
	_, err = client.CreateRun(ctx, model.RunRequest{})
	require.Error(t, err)
	_, err = client.GetRun(ctx, "BAD", 0)
	require.Error(t, err)
	require.Error(t, client.DeleteRun(ctx, "BAD"))

	// API errors on create, get, list pods, delete.
	errCS := fake.NewClientset()
	errCS.PrependReactor("create", "jobs", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("create boom")
	})
	errCS.PrependReactor("get", "jobs", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("get boom")
	})
	errCS.PrependReactor("delete", "jobs", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("delete boom")
	})
	errClient := kube.NewK8sClient(errCS, testConfig(), logger)
	_, err = errClient.CreateRun(ctx, testReq())
	require.ErrorContains(t, err, "create boom")
	_, err = errClient.GetRun(ctx, "run-01", 0)
	require.ErrorContains(t, err, "get boom")
	require.ErrorContains(t, errClient.DeleteRun(ctx, "run-01"), "delete boom")

	// Pod list error is logged and GetRun still succeeds.
	listErrCS := fake.NewClientset(newTestJob("run-01", batchv1.JobStatus{}))
	listErrCS.PrependReactor("list", "pods", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("list boom")
	})
	listErrClient := kube.NewK8sClient(listErrCS, testConfig(), logger)
	st, err := listErrClient.GetRun(ctx, "run-01", 10)
	require.NoError(t, err)
	require.Equal(t, "Pending", st.Phase)
}
