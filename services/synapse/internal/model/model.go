package model

import (
	"context"
	"errors"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/azylman/aerial/pkg/prwire"
)

var ErrInvalidTargetID = errors.New("target_id must be a valid Discord snowflake (17-20 digits)")

// DeployingPR holds metadata for a PR currently undergoing deployment rollout.
type DeployingPR struct {
	ID       int64          `json:"id"`
	Repo     string         `json:"repo"`
	PRNumber int            `json:"pr_number"`
	Branch   string         `json:"branch"`
	HeadSHA  string         `json:"head_sha"`
	MergeSHA string         `json:"merge_sha"`
	TargetID string         `json:"target_id"`
	Jobs     []string       `json:"jobs,omitempty"`
	Metadata map[string]any `json:"metadata"`
}

// PRBuildLifecycle is the PRObject lifecycle fence image-build consumers read
// without inspecting transport metadata.
type PRBuildLifecycle struct {
	Status   string
	HeadSHA  string
	MergeSHA string
	Started  bool
}

// DeployEvent represents a deployment or sync lifecycle event.
type DeployEvent struct {
	Event          string              `json:"event"`
	JobName        string              `json:"job_name"`
	SourceKind     string              `json:"source_kind,omitempty"`
	ExpectedJobs   []string            `json:"expected_jobs,omitempty"`
	Repo           string              `json:"repo,omitempty"`
	CommitSHA      string              `json:"commit_sha,omitempty"`
	PRNumber       int                 `json:"pr_number,omitempty"`
	TargetID       string              `json:"target_id,omitempty"`
	Image          string              `json:"image,omitempty"`
	Digest         string              `json:"digest,omitempty"`
	Status         string              `json:"status"`
	DeploymentID   string              `json:"deployment_id,omitempty"`
	Details        string              `json:"details,omitempty"`
	InvolvedObject *FluxInvolvedObject `json:"involved_object,omitempty"`
	Timestamp      time.Time           `json:"timestamp"`
}

// FluxInvolvedObject identifies the resource associated with a Flux notification event.
type FluxInvolvedObject struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

// FluxAlertEvent represents an alert event payload emitted by Flux notification-controller.
type FluxAlertEvent struct {
	InvolvedObject FluxInvolvedObject `json:"involvedObject"`
	Severity       string             `json:"severity"`
	Timestamp      time.Time          `json:"timestamp"`
	Message        string             `json:"message"`
	Reason         string             `json:"reason"`
	Metadata       map[string]string  `json:"metadata,omitempty"`
	Repo           string             `json:"repo,omitempty"`
}

// FluxKustomizationRef identifies a Flux Kustomization object.
type FluxKustomizationRef = prwire.FluxKustomizationRef

// FluxSourceRef is a Kustomization spec.sourceRef.
type FluxSourceRef = prwire.FluxSourceRef

// FluxCondition represents a condition status in Flux and Kubernetes resources.
type FluxCondition = prwire.FluxCondition

// KustomizationObservation is the live state of one Flux Kustomization as seen by a LIST or WATCH.
type KustomizationObservation = prwire.KustomizationObservation

// WorkloadRollout is the rollout state of one Deployment, StatefulSet, DaemonSet, RestateDeployment or RestateCluster.
type WorkloadRollout = prwire.WorkloadRollout

// ConfigMapChange records when a Flux-managed ConfigMap was last written.
type ConfigMapChange = prwire.ConfigMapChange

// WorkloadImageRef is the subset of a workload needed to map images to their owning Kustomization.
type WorkloadImageRef = prwire.WorkloadImageRef

// KubeLabelSelector defines Kubernetes label match requirements.
type KubeLabelSelector = prwire.KubeLabelSelector

// KubeOwnerReference represents a Kubernetes metadata.ownerReferences item.
type KubeOwnerReference = prwire.KubeOwnerReference

// KubeManagedField is one metadata.managedFields entry.
type KubeManagedField = prwire.KubeManagedField

// KubeObjectMeta is the object metadata read from Kubernetes workloads and ConfigMaps.
type KubeObjectMeta = prwire.KubeObjectMeta

// KubeResourceRequirements defines CPU and memory limits and requests.
type KubeResourceRequirements = prwire.KubeResourceRequirements

// GitHubWebhookArgs contains payload data for durable background processing of GitHub webhooks.
type GitHubWebhookArgs struct {
	Event    string `json:"event"`
	Delivery string `json:"delivery"`
	Body     []byte `json:"body"`
}

// DeployWebhookArgs contains payload data for durable background processing of deployment webhooks.
type DeployWebhookArgs struct {
	IdempotencyKey string      `json:"idempotency_key,omitempty"`
	Event          DeployEvent `json:"event"`
}

// DiscordMessageIngressRequest represents the payload delivered to Eri for message ingress.
type DiscordMessageIngressRequest struct {
	Agent     string             `json:"agent,omitempty"`
	BotUserID string             `json:"bot_user_id,omitempty"`
	RoleNames map[string]string  `json:"role_names,omitempty"`
	Message   *discordgo.Message `json:"message"`
}

// DiscordIngressArgs contains payload data for JetStream queueing of Discord message ingress events.
type DiscordIngressArgs struct {
	MessageID string             `json:"message_id"`
	Agent     string             `json:"agent,omitempty"`
	BotUserID string             `json:"bot_user_id,omitempty"`
	RoleNames map[string]string  `json:"role_names,omitempty"`
	Message   *discordgo.Message `json:"message"`
}

// DiscordInteractionArgs contains payload data for JetStream queueing of Discord interaction events.
type DiscordInteractionArgs struct {
	InteractionID string                 `json:"interaction_id"`
	Agent         string                 `json:"agent,omitempty"`
	Interaction   *discordgo.Interaction `json:"interaction"`
}

type PromptRequest struct {
	ChannelID string `json:"channel_id"`
	Prompt    string `json:"prompt"`
	Effort    string `json:"effort,omitempty"`
}

type DispatchRequest struct {
	ID           string `json:"id,omitempty"`
	Source       string `json:"source"`
	SessionID    string `json:"session_id,omitempty"`
	TargetID     string `json:"target_id,omitempty"`
	Prompt       string `json:"prompt"`
	Effort       string `json:"effort,omitempty"`
	SkipIfActive bool   `json:"skip_if_active,omitempty"`
}

type DirectMessageRequest struct {
	ChannelID string `json:"channel_id"`
	Content   string `json:"content"`
}

// OutboundDispatcher delivers outbound Discord events and direct messages.
type OutboundDispatcher interface {
	DispatchDirectMessage(ctx context.Context, req DirectMessageRequest) error
	DispatchDiscordMessage(ctx context.Context, req DiscordMessageIngressRequest) error
	DispatchDiscordInteractionForAgent(ctx context.Context, agent string, interaction *discordgo.Interaction) error
}

type GitHubPRRepo struct {
	ID       int64  `json:"id,omitempty"`
	FullName string `json:"full_name,omitempty"`
	Fork     bool   `json:"fork,omitempty"`
	URL      string `json:"url,omitempty"`
}

type GitHubPRRef struct {
	Ref  string        `json:"ref"`
	SHA  string        `json:"sha"`
	Repo *GitHubPRRepo `json:"repo,omitempty"`
}

type GitHubPullRequest struct {
	NodeID         string      `json:"node_id"`
	Number         int         `json:"number"`
	State          string      `json:"state"`
	Title          string      `json:"title"`
	Body           string      `json:"body"`
	Head           GitHubPRRef `json:"head"`
	Base           GitHubPRRef `json:"base"`
	Draft          bool        `json:"draft"`
	Merged         bool        `json:"merged"`
	MergeCommitSHA string      `json:"merge_commit_sha"`
	Mergeable      *bool       `json:"mergeable,omitempty"`
	MergeableState string      `json:"mergeable_state,omitempty"`
	User           struct {
		Login string `json:"login"`
	} `json:"user"`
}

// AerialPRMetadata captures structured metadata trailers in PR descriptions.
type AerialPRMetadata struct {
	TargetID string `json:"target_id,omitempty"`
	BotID    string `json:"bot_id,omitempty"`
	Agent    string `json:"agent,omitempty"`
}

// OK reports whether any metadata fields are set.
func (m AerialPRMetadata) OK() bool {
	return m.TargetID != "" || m.BotID != "" || m.Agent != ""
}

// OwningAgent returns the explicit Agent if set, otherwise falling back to BotID.
func (m AerialPRMetadata) OwningAgent() string {
	if m.Agent != "" {
		return m.Agent
	}
	return m.BotID
}
