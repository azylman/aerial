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

	"github.com/azylman/aerial/services/rrsi-evaluator/internal/model"
)

var (
	// ErrNotFound indicates the requested RRSI trial Job does not exist.
	ErrNotFound = errors.New("rrsi run not found")
	// ErrAlreadyExists indicates an RRSI trial Job with the same run ID already exists.
	ErrAlreadyExists = errors.New("rrsi run already exists")
	// ErrRunnerImageNotAllowed indicates a caller-supplied runner_image is not in the operator allowlist.
	ErrRunnerImageNotAllowed = errors.New("runner_image is not allowed by operator configuration")
	// ErrDomainImageNotAllowed indicates a caller-supplied domain_image is not in the operator allowlist.
	ErrDomainImageNotAllowed = errors.New("domain_image is not allowed by operator configuration")
)

// JobClient manages RRSI trial Kubernetes Jobs.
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

// CreateRun builds and submits a new RRSI trial Job.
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

// GetRun returns the current status of an RRSI trial Job and optional container log tail.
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

	pod := c.findJobPod(ctx, jobName)
	logTail := c.maybeFetchPodLogs(ctx, jobName, pod, tailLines)
	return jobToRunStatus(job, pod, logTail), nil
}

func (c *K8sClient) findJobPod(ctx context.Context, jobName string) *corev1.Pod {
	pods, err := c.cs.CoreV1().Pods(c.cfg.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "job-name=" + jobName,
	})
	if err != nil {
		c.logger.WarnContext(ctx, "rrsi-evaluator: list pods for job failed", "job", jobName, "err", err)
		return nil
	}
	if len(pods.Items) == 0 {
		return nil
	}
	return &pods.Items[0]
}

func (c *K8sClient) maybeFetchPodLogs(ctx context.Context, jobName string, pod *corev1.Pod, tailLines int) string {
	if tailLines <= 0 || pod == nil {
		return ""
	}
	limit := int64(min(tailLines, model.MaxLogTailLines))
	container, tryPrev := selectLogTarget(pod)
	if tryPrev {
		if raw, err := c.readPodLog(ctx, pod.Name, container, limit, true); err == nil && len(raw) > 0 {
			return string(raw)
		}
	}
	raw, err := c.readPodLog(ctx, pod.Name, container, limit, false)
	if err != nil {
		c.logger.WarnContext(ctx, "rrsi-evaluator: fetch pod logs failed", "job", jobName, "pod", pod.Name, "container", container, "err", err)
		return ""
	}
	return string(raw)
}

func selectLogTarget(pod *corev1.Pod) (string, bool) {
	if verifyHasStarted(pod) {
		return verifyContainerName, false
	}
	if failingInit, ok := findFailingInitContainer(pod.Status.InitContainerStatuses, true, !trialHasStarted(pod)); ok {
		return failingInit.Name, failingInit.RestartCount > 0
	}
	if trialIsRunning(pod) {
		return trialContainerName, false
	}
	return verifyContainerName, false
}

func (c *K8sClient) readPodLog(ctx context.Context, podName, container string, tailLines int64, previous bool) ([]byte, error) {
	return c.cs.CoreV1().Pods(c.cfg.Namespace).GetLogs(podName, &corev1.PodLogOptions{
		Container: container,
		TailLines: &tailLines,
		Previous:  previous,
	}).DoRaw(ctx)
}

// DeleteRun deletes an RRSI trial Job with Background propagation.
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
	if phase, msg, ok := terminalConditionPhase(job.Status.Conditions, failMsg); ok {
		return phase, msg
	}
	switch {
	case job.Status.Succeeded > 0:
		return phaseSucceeded, ""
	case job.Status.Failed > 0, failMsg != "":
		return phaseFailed, failMsg
	case pod != nil && pod.Status.Phase == corev1.PodPending && !trialHasStarted(pod):
		return phasePending, ""
	case job.Status.Active > 0:
		return phaseRunning, ""
	default:
		return phasePending, ""
	}
}

func terminalConditionPhase(conds []batchv1.JobCondition, failMsg string) (string, string, bool) {
	for _, cond := range conds {
		if cond.Status != corev1.ConditionTrue {
			continue
		}
		if cond.Type == batchv1.JobComplete {
			return phaseSucceeded, "", true
		}
		if cond.Type == batchv1.JobFailed {
			return phaseFailed, failMsg, true
		}
	}
	return "", "", false
}

func failingPodMessage(pod *corev1.Pod) string {
	if pod == nil {
		return ""
	}
	if failing, ok := findFailingInitContainer(pod.Status.InitContainerStatuses, !verifyHasStarted(pod), !trialHasStarted(pod)); ok {
		return formatContainerFailure(failing)
	}
	if failing, ok := findFailingContainer(pod.Status.ContainerStatuses, false); ok {
		return formatContainerFailure(failing)
	}
	return ""
}

func verifyHasStarted(pod *corev1.Pod) bool {
	for _, st := range pod.Status.ContainerStatuses {
		if st.Name != verifyContainerName {
			continue
		}
		return st.State.Running != nil || st.State.Terminated != nil || st.RestartCount > 0
	}
	return false
}

func trialHasStarted(pod *corev1.Pod) bool {
	for _, st := range pod.Status.InitContainerStatuses {
		if st.Name != trialContainerName {
			continue
		}
		return st.State.Running != nil || st.State.Terminated != nil || st.RestartCount > 0
	}
	return false
}

func trialIsRunning(pod *corev1.Pod) bool {
	for _, st := range pod.Status.InitContainerStatuses {
		if st.Name != trialContainerName {
			continue
		}
		return st.State.Running != nil
	}
	return false
}

func findFailingInitContainer(statuses []corev1.ContainerStatus, includeTrialTerminated, includeOtherTerminated bool) (corev1.ContainerStatus, bool) {
	for _, st := range statuses {
		if st.Name == trialContainerName && isFailingContainer(st, includeTrialTerminated) {
			return st, true
		}
	}
	for _, st := range statuses {
		if st.Name == trialContainerName {
			continue
		}
		if isFailingContainer(st, includeOtherTerminated) {
			return st, true
		}
	}
	return corev1.ContainerStatus{}, false
}

func findFailingContainer(statuses []corev1.ContainerStatus, includeTerminated bool) (corev1.ContainerStatus, bool) {
	for _, st := range statuses {
		if isFailingContainer(st, includeTerminated) {
			return st, true
		}
	}
	return corev1.ContainerStatus{}, false
}

func isFailingContainer(st corev1.ContainerStatus, includeTerminated bool) bool {
	if st.State.Waiting != nil && isFatalWaitingReason(st.State.Waiting.Reason) {
		return true
	}
	return includeTerminated && st.State.Terminated != nil && st.State.Terminated.ExitCode != 0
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
	msg := describeContainerState(st)
	if len(msg) > maxStatusMessageLen {
		return msg[:maxStatusMessageLen-3] + "..."
	}
	return msg
}

func describeContainerState(st corev1.ContainerStatus) string {
	switch {
	case st.State.Waiting != nil:
		return appendDetail(st.Name+": "+st.State.Waiting.Reason, st.State.Waiting.Message)
	case st.State.Terminated != nil:
		reason := st.State.Terminated.Reason
		if reason == "" {
			reason = "Terminated"
		}
		base := fmt.Sprintf("%s: %s (exit %d)", st.Name, reason, st.State.Terminated.ExitCode)
		return appendDetail(base, st.State.Terminated.Message)
	default:
		return ""
	}
}

func appendDetail(base, detail string) string {
	if trimmed := strings.TrimSpace(detail); trimmed != "" {
		return base + ": " + trimmed
	}
	return base
}
