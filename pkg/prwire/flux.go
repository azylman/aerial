package prwire

import (
	"fmt"
	"strings"
	"time"
)

// FluxKustomizationRef identifies a Flux Kustomization object.
type FluxKustomizationRef struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Path      string `json:"path,omitempty"`
}

// FluxSourceRef is a Kustomization spec.sourceRef.
type FluxSourceRef struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

// FluxCondition represents a condition status in Flux and Kubernetes resources.
type FluxCondition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// KustomizationObservation is the live state of one Flux Kustomization.
type KustomizationObservation struct {
	Ref                    FluxKustomizationRef `json:"ref"`
	Suspended              bool                 `json:"suspended,omitempty"`
	RequestedAt            string               `json:"requested_at,omitempty"`
	LastHandledReconcileAt string               `json:"last_handled_reconcile_at,omitempty"`
	LastAppliedRevision    string               `json:"last_applied_revision,omitempty"`
	SourceRef              FluxSourceRef        `json:"source_ref"`
	Conditions             []FluxCondition      `json:"conditions,omitempty"`
}

// KubeResourceRequirements defines CPU and memory limits and requests.
type KubeResourceRequirements struct {
	Limits   map[string]string `json:"limits,omitempty"`
	Requests map[string]string `json:"requests,omitempty"`
}

// KubeLabelSelector defines Kubernetes label match requirements.
type KubeLabelSelector struct {
	MatchLabels      map[string]string `json:"matchLabels,omitempty"`
	MatchExpressions []struct {
		Key      string   `json:"key"`
		Operator string   `json:"operator"`
		Values   []string `json:"values,omitempty"`
	} `json:"matchExpressions,omitempty"`
}

// KubeOwnerReference represents a Kubernetes metadata.ownerReferences item.
type KubeOwnerReference struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	UID        string `json:"uid"`
	Controller bool   `json:"controller"`
}

// KubeManagedField is one metadata.managedFields entry.
type KubeManagedField struct {
	Time        time.Time `json:"time"`
	Subresource string    `json:"subresource"`
}

// KubeObjectMeta is the object metadata read from Kubernetes workloads and ConfigMaps.
type KubeObjectMeta struct {
	UID               string               `json:"uid,omitempty"`
	Labels            map[string]string    `json:"labels,omitempty"`
	Name              string               `json:"name"`
	Namespace         string               `json:"namespace"`
	Generation        int64                `json:"generation,omitempty"`
	Annotations       map[string]string    `json:"annotations,omitempty"`
	ManagedFields     []KubeManagedField   `json:"managedFields,omitempty"`
	DeletionTimestamp string               `json:"deletionTimestamp,omitempty"`
	Finalizers        []string             `json:"finalizers,omitempty"`
	OwnerReferences   []KubeOwnerReference `json:"ownerReferences,omitempty"`
}

// WorkloadRollout is the rollout state of one Deployment, StatefulSet, DaemonSet, RestateDeployment or RestateCluster.
type WorkloadRollout struct {
	UID                      string                   `json:"uid,omitempty"`
	Selector                 *KubeLabelSelector       `json:"selector,omitempty"`
	Kind                     string                   `json:"kind"`
	Namespace                string                   `json:"namespace"`
	Name                     string                   `json:"name"`
	Images                   []string                 `json:"images,omitempty"`
	ChangedAt                time.Time                `json:"changed_at,omitempty"`
	Annotations              map[string]string        `json:"annotations,omitempty"`
	ConfigMapRefs            []string                 `json:"config_map_refs,omitempty"`
	Generation               int64                    `json:"generation,omitempty"`
	ObservedGeneration       int64                    `json:"observed_generation,omitempty"`
	Replicas                 int32                    `json:"replicas,omitempty"`
	UpdatedReplicas          int32                    `json:"updated_replicas,omitempty"`
	AvailableReplicas        int32                    `json:"available_replicas,omitempty"`
	StatusReplicas           int32                    `json:"status_replicas,omitempty"`
	UpdateRevision           string                   `json:"update_revision,omitempty"`
	CurrentRevision          string                   `json:"current_revision,omitempty"`
	DesiredNumberScheduled   int32                    `json:"desired_number_scheduled,omitempty"`
	UpdatedNumberScheduled   int32                    `json:"updated_number_scheduled,omitempty"`
	NumberAvailable          int32                    `json:"number_available,omitempty"`
	ProgressDeadlineExceeded bool                     `json:"progress_deadline_exceeded,omitempty"`
	ReadyReplicas            int32                    `json:"ready_replicas,omitempty"`
	DeploymentID             string                   `json:"deployment_id,omitempty"`
	ReadyConditionTrue       bool                     `json:"ready_condition_true,omitempty"`
	ManagedWorkloads         []WorkloadRollout        `json:"managed_workloads,omitempty"`
	Env                      map[string]string        `json:"env,omitempty"`
	Resources                KubeResourceRequirements `json:"resources,omitempty"`
	DeletionTimestamp        string                   `json:"deletion_timestamp,omitempty"`
	Finalizers               []string                 `json:"finalizers,omitempty"`
}

// ConfigMapChange records when a Flux-managed ConfigMap was last written.
type ConfigMapChange struct {
	Namespace string    `json:"namespace"`
	Name      string    `json:"name"`
	ChangedAt time.Time `json:"changed_at"`
}

// WorkloadImageRef is the subset of a workload needed to map images to their owning Kustomization.
type WorkloadImageRef struct {
	Labels            map[string]string `json:"labels,omitempty"`
	Images            []string          `json:"images,omitempty"`
	DeletionTimestamp string            `json:"deletion_timestamp,omitempty"`
}

// CleanRevisionSHA extracts the commit SHA from a Flux revision metadata string.
// Formats observed from Flux: "branch@sha1:1234abcd...", "sha1:1234abcd...", "branch@1234abcd...", "tag:v1.0.0", or bare "1234abcd...".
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

// FormatCollaboratorPRTarget builds a markdown link and metadata summary for a PR.
func FormatCollaboratorPRTarget(repo string, prNumber int, prTitle, branch, headSHA string) string {
	normRepo := strings.TrimSpace(repo)
	cleanTitle := strings.TrimSpace(prTitle)
	cleanBranch := strings.TrimPrefix(strings.TrimSpace(branch), "refs/heads/")
	shortSHA := strings.TrimSpace(headSHA)
	if len(shortSHA) > 7 {
		shortSHA = shortSHA[:7]
	}

	prLink := fmt.Sprintf("[%s#%d](https://github.com/%s/pull/%d)", normRepo, prNumber, normRepo, prNumber)
	if normRepo == "" {
		prLink = fmt.Sprintf("PR #%d", prNumber)
	}

	var meta []string
	if cleanTitle != "" {
		meta = append(meta, fmt.Sprintf("%q", cleanTitle))
	}
	if cleanBranch != "" {
		meta = append(meta, "branch: "+cleanBranch)
	}
	if shortSHA != "" {
		meta = append(meta, "commit: "+shortSHA)
	}
	if len(meta) > 0 {
		return fmt.Sprintf("%s (%s)", prLink, strings.Join(meta, ", "))
	}
	return prLink
}
