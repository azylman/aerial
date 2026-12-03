package kube

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/samber/oops"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/azylman/aerial/services/eval-launcher/internal/model"
)

var (
	// ErrNotFound indicates the requested eval Job does not exist.
	ErrNotFound = errors.New("eval run not found")
	// ErrAlreadyExists indicates an eval Job with the same run ID already exists.
	ErrAlreadyExists = errors.New("eval run already exists")
)

// JobClient manages eval-runner Kubernetes Jobs.
type JobClient interface {
	CreateRun(ctx context.Context, req model.RunRequest) (model.RunStatus, error)
	GetRun(ctx context.Context, runID string, tailLines int) (model.RunStatus, error)
	DeleteRun(ctx context.Context, runID string) error
}

// K8sClient implements JobClient against a Kubernetes API server.
type K8sClient struct {
	cs     kubernetes.Interface
	cfg    JobTemplateConfig
	logger *slog.Logger
}

// NewK8sClient constructs a K8sClient with an explicit kubernetes.Interface and logger.
func NewK8sClient(cs kubernetes.Interface, cfg JobTemplateConfig, logger *slog.Logger) *K8sClient {
	if logger == nil {
		logger = slog.Default()
	}
	return &K8sClient{cs: cs, cfg: cfg, logger: logger}
}

// NewInClusterClient constructs a K8sClient using in-cluster ServiceAccount credentials.
func NewInClusterClient(cfg JobTemplateConfig, logger *slog.Logger) (*K8sClient, error) {
	if err := cfg.Validate(); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "validate config")
	}
	rc, err := rest.InClusterConfig()
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "load in-cluster config")
	}
	cs, err := kubernetes.NewForConfig(rc)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "build kubernetes clientset")
	}
	return NewK8sClient(cs, cfg, logger), nil
}

// CreateRun builds and submits a new eval Job.
func (c *K8sClient) CreateRun(ctx context.Context, req model.RunRequest) (model.RunStatus, error) {
	job, err := BuildEvalJob(c.cfg, req)
	if err != nil {
		return model.RunStatus{}, err
	}
	created, err := c.cs.BatchV1().Jobs(c.cfg.Namespace).Create(ctx, job, metav1.CreateOptions{})
	if err != nil {
		if apierrors.IsAlreadyExists(err) {
			return model.RunStatus{}, oops.In(errDomain).With("run_id", req.RunID).Errorf("%w: %s", ErrAlreadyExists, req.RunID)
		}
		return model.RunStatus{}, oops.In(errDomain).With("job", job.Name).Wrapf(err, "create job %s", job.Name)
	}
	return jobToRunStatus(created, nil, ""), nil
}

// GetRun returns the current status of an eval Job and optional container log tail.
func (c *K8sClient) GetRun(ctx context.Context, runID string, tailLines int) (model.RunStatus, error) {
	if err := model.ValidateRunID(runID); err != nil {
		return model.RunStatus{}, err
	}
	jobName := JobName(runID)
	job, err := c.cs.BatchV1().Jobs(c.cfg.Namespace).Get(ctx, jobName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return model.RunStatus{}, oops.In(errDomain).With("run_id", runID).Errorf("%w: %s", ErrNotFound, runID)
		}
		return model.RunStatus{}, oops.In(errDomain).With("job", jobName).Wrapf(err, "get job %s", jobName)
	}

	var pod *corev1.Pod
	pods, err := c.cs.CoreV1().Pods(c.cfg.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "job-name=" + jobName,
	})
	if err != nil {
		c.logger.WarnContext(ctx, "eval-launcher: list pods for job failed", "job", jobName, "err", err)
	} else if len(pods.Items) > 0 {
		pod = &pods.Items[0]
	}

	var logTail string
	if tailLines > 0 && pod != nil {
		if tailLines > model.MaxLogTailLines {
			tailLines = model.MaxLogTailLines
		}
		logTail = c.fetchPodLogs(ctx, jobName, pod, int64(tailLines))
	}

	return jobToRunStatus(job, pod, logTail), nil
}

func (c *K8sClient) fetchPodLogs(ctx context.Context, jobName string, pod *corev1.Pod, tailLines int64) string {
	container := runnerContainerName
	tryPrevious := false
	if !runnerHasStarted(pod) {
		if failingInit, ok := findFailingContainer(pod.Status.InitContainerStatuses, true); ok {
			container = failingInit.Name
			tryPrevious = failingInit.RestartCount > 0
		}
	}

	if tryPrevious {
		raw, err := c.cs.CoreV1().Pods(c.cfg.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{
			Container: container,
			TailLines: &tailLines,
			Previous:  true,
		}).DoRaw(ctx)
		if err == nil && len(raw) > 0 {
			return string(raw)
		}
	}

	raw, logErr := c.cs.CoreV1().Pods(c.cfg.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{
		Container: container,
		TailLines: &tailLines,
	}).DoRaw(ctx)
	if logErr != nil {
		c.logger.WarnContext(ctx, "eval-launcher: fetch pod logs failed", "job", jobName, "pod", pod.Name, "container", container, "err", logErr)
		return ""
	}
	return string(raw)
}

// DeleteRun deletes an eval Job with Background propagation.
func (c *K8sClient) DeleteRun(ctx context.Context, runID string) error {
	if err := model.ValidateRunID(runID); err != nil {
		return err
	}
	jobName := JobName(runID)
	bg := metav1.DeletePropagationBackground
	err := c.cs.BatchV1().Jobs(c.cfg.Namespace).Delete(ctx, jobName, metav1.DeleteOptions{
		PropagationPolicy: &bg,
	})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return oops.In(errDomain).With("run_id", runID).Errorf("%w: %s", ErrNotFound, runID)
		}
		return oops.In(errDomain).With("job", jobName).Wrapf(err, "delete job %s", jobName)
	}
	return nil
}

const (
	maxStatusMessageLen = 256

	phasePending   = "Pending"
	phaseRunning   = "Running"
	phaseSucceeded = "Succeeded"
	phaseFailed    = "Failed"
)

func jobToRunStatus(job *batchv1.Job, pod *corev1.Pod, logTail string) model.RunStatus {
	runID := job.Labels[labelEvalRunID]
	engine := job.Labels[labelEvalEngine]
	mode := job.Labels[labelEvalMode]

	phase, msg := deriveJobPhase(job, pod)
	var podName string
	if pod != nil {
		podName = pod.Name
	}

	status := model.RunStatus{
		RunID:        runID,
		JobName:      job.Name,
		Phase:        phase,
		Message:      msg,
		PodName:      podName,
		ArtifactsDir: ArtifactsDir(runID, engine, mode),
		LogTail:      logTail,
	}
	if job.Status.StartTime != nil {
		t := job.Status.StartTime.UTC()
		status.StartedAt = &t
	}
	if job.Status.CompletionTime != nil {
		t := job.Status.CompletionTime.UTC()
		status.CompletedAt = &t
	}
	return status
}

func deriveJobPhase(job *batchv1.Job, pod *corev1.Pod) (string, string) {
	failMsg := failingPodMessage(pod)
	for _, cond := range job.Status.Conditions {
		if cond.Status != corev1.ConditionTrue {
			continue
		}
		switch cond.Type {
		case batchv1.JobComplete:
			return phaseSucceeded, ""
		case batchv1.JobFailed:
			return phaseFailed, failMsg
		case batchv1.JobSuspended, batchv1.JobFailureTarget, batchv1.JobSuccessCriteriaMet:
			// Non-terminal conditions; fall through to counters.
		}
	}
	if job.Status.Succeeded > 0 {
		return phaseSucceeded, ""
	}
	if job.Status.Failed > 0 {
		return phaseFailed, failMsg
	}
	if failMsg != "" {
		return phaseFailed, failMsg
	}
	if pod != nil && pod.Status.Phase == corev1.PodPending {
		return phasePending, ""
	}
	if job.Status.Active > 0 {
		return phaseRunning, ""
	}
	return phasePending, ""
}

func failingPodMessage(pod *corev1.Pod) string {
	if pod == nil {
		return ""
	}
	if failing, ok := findFailingContainer(pod.Status.InitContainerStatuses, !runnerHasStarted(pod)); ok {
		return formatContainerFailure(failing)
	}
	if failing, ok := findFailingContainer(pod.Status.ContainerStatuses, false); ok {
		return formatContainerFailure(failing)
	}
	return ""
}

func runnerHasStarted(pod *corev1.Pod) bool {
	for _, st := range pod.Status.ContainerStatuses {
		if st.Name != runnerContainerName {
			continue
		}
		return st.State.Running != nil || st.State.Terminated != nil || st.RestartCount > 0
	}
	return false
}

func findFailingContainer(statuses []corev1.ContainerStatus, includeTerminated bool) (corev1.ContainerStatus, bool) {
	for _, st := range statuses {
		if st.State.Waiting != nil && isFatalWaitingReason(st.State.Waiting.Reason) {
			return st, true
		}
		if includeTerminated && st.State.Terminated != nil && st.State.Terminated.ExitCode != 0 {
			return st, true
		}
	}
	return corev1.ContainerStatus{}, false
}

func isFatalWaitingReason(reason string) bool {
	switch reason {
	case "CrashLoopBackOff", "ErrImagePull", "ImagePullBackOff", "CreateContainerConfigError", "InvalidImageName", "RunContainerError":
		return true
	default:
		return false
	}
}

func formatContainerFailure(st corev1.ContainerStatus) string {
	var msg string
	if st.State.Waiting != nil {
		msg = st.Name + ": " + st.State.Waiting.Reason
		if detail := strings.TrimSpace(st.State.Waiting.Message); detail != "" {
			msg += ": " + detail
		}
	} else if st.State.Terminated != nil {
		reason := st.State.Terminated.Reason
		if reason == "" {
			reason = "Terminated"
		}
		msg = fmt.Sprintf("%s: %s (exit %d)", st.Name, reason, st.State.Terminated.ExitCode)
		if detail := strings.TrimSpace(st.State.Terminated.Message); detail != "" {
			msg += ": " + detail
		}
	}
	if len(msg) > maxStatusMessageLen {
		return msg[:maxStatusMessageLen-3] + "..."
	}
	return msg
}
