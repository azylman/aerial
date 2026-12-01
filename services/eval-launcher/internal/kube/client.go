package kube

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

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
		return nil, fmt.Errorf("validate config: %w", err)
	}
	rc, err := rest.InClusterConfig()
	if err != nil {
		return nil, fmt.Errorf("load in-cluster config: %w", err)
	}
	cs, err := kubernetes.NewForConfig(rc)
	if err != nil {
		return nil, fmt.Errorf("build kubernetes clientset: %w", err)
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
			return model.RunStatus{}, fmt.Errorf("%w: %s", ErrAlreadyExists, req.RunID)
		}
		return model.RunStatus{}, fmt.Errorf("create job %s: %w", job.Name, err)
	}
	return jobToRunStatus(created, "", ""), nil
}

// GetRun returns the current status of an eval Job and optional runner container log tail.
func (c *K8sClient) GetRun(ctx context.Context, runID string, tailLines int) (model.RunStatus, error) {
	if err := model.ValidateRunID(runID); err != nil {
		return model.RunStatus{}, err
	}
	jobName := JobName(runID)
	job, err := c.cs.BatchV1().Jobs(c.cfg.Namespace).Get(ctx, jobName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return model.RunStatus{}, fmt.Errorf("%w: %s", ErrNotFound, runID)
		}
		return model.RunStatus{}, fmt.Errorf("get job %s: %w", jobName, err)
	}

	var podName string
	pods, err := c.cs.CoreV1().Pods(c.cfg.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "job-name=" + jobName,
	})
	if err != nil {
		c.logger.WarnContext(ctx, "eval-launcher: list pods for job failed", "job", jobName, "err", err)
	} else if len(pods.Items) > 0 {
		podName = pods.Items[0].Name
	}

	var logTail string
	if tailLines > 0 && podName != "" {
		if tailLines > model.MaxLogTailLines {
			tailLines = model.MaxLogTailLines
		}
		tail := int64(tailLines)
		raw, logErr := c.cs.CoreV1().Pods(c.cfg.Namespace).GetLogs(podName, &corev1.PodLogOptions{
			Container: runnerContainerName,
			TailLines: &tail,
		}).DoRaw(ctx)
		if logErr != nil {
			c.logger.WarnContext(ctx, "eval-launcher: fetch pod logs failed", "job", jobName, "pod", podName, "err", logErr)
		} else {
			logTail = string(raw)
		}
	}

	return jobToRunStatus(job, podName, logTail), nil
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
			return fmt.Errorf("%w: %s", ErrNotFound, runID)
		}
		return fmt.Errorf("delete job %s: %w", jobName, err)
	}
	return nil
}

func jobToRunStatus(job *batchv1.Job, podName, logTail string) model.RunStatus {
	runID := job.Labels[labelEvalRunID]
	engine := job.Labels[labelEvalEngine]
	mode := job.Labels[labelEvalMode]

	status := model.RunStatus{
		RunID:        runID,
		JobName:      job.Name,
		Phase:        deriveJobPhase(job),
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

func deriveJobPhase(job *batchv1.Job) string {
	for _, cond := range job.Status.Conditions {
		if cond.Status != corev1.ConditionTrue {
			continue
		}
		switch cond.Type {
		case batchv1.JobComplete:
			return "Succeeded"
		case batchv1.JobFailed:
			return "Failed"
		case batchv1.JobSuspended, batchv1.JobFailureTarget, batchv1.JobSuccessCriteriaMet:
			// Non-terminal conditions; fall through to counters.
		}
	}
	if job.Status.Succeeded > 0 {
		return "Succeeded"
	}
	if job.Status.Failed > 0 {
		return "Failed"
	}
	if job.Status.Active > 0 {
		return "Running"
	}
	return "Pending"
}
