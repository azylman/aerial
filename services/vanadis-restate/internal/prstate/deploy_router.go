package prstate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	restate "github.com/restatedev/sdk-go"

	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/pubsub"
)

// FluxTriggerPublisher publishes Flux sync triggers on aerial.events.flux.<event>
// for haro event watches. BusFactPublisher implements this interface.
type FluxTriggerPublisher interface {
	PublishFluxTrigger(ctx context.Context, subject, msgID string, ev pubsub.ExternalEvent) error
}

// PRDeployRouterService is a stateless Restate Service registered alongside
// PRObject and RepoObject. It resolves Flux InvolvedObject -> repo outside any
// exclusive ObjectContext lock, publishes haro Flux triggers on NATS JetStream,
// and forwards the normalized deploy alert via one-way ObjectSend to PRObject
// or RepoObject.
type PRDeployRouterService struct {
	kube     KubeEffector
	triggers FluxTriggerPublisher
}

// NewPRDeployRouterService builds the stateless PRDeployRouter service.
func NewPRDeployRouterService() *PRDeployRouterService {
	return &PRDeployRouterService{}
}

// ServiceName returns the frozen Restate service name for PRDeployRouter.
func (*PRDeployRouterService) ServiceName() string {
	return prwire.PRDeployRouterServiceName
}

// WithKube injects the Kubernetes/Flux read boundary and returns s.
func (s *PRDeployRouterService) WithKube(k KubeEffector) *PRDeployRouterService {
	s.kube = k
	return s
}

// WithFluxTriggerPublisher injects the NATS JetStream trigger publisher and returns s.
func (s *PRDeployRouterService) WithFluxTriggerPublisher(p FluxTriggerPublisher) *PRDeployRouterService {
	s.triggers = p
	return s
}

var (
	errDeployRouterMissingEvent  = errors.New("prstate: deploy alert requires event")
	errDeployRouterMissingTarget = errors.New("prstate: deploy alert requires repo or involved_object.name")
)

// HandleDeployAlert validates required fields, resolves InvolvedObject -> repo
// when Repo is empty, emits haro aerial.events.flux.<sync_success|sync_failed>
// triggers, and forwards to PRObject.HandleDeployAlert or
// RepoObject.HandleDeployAlertBySHA.
func (s *PRDeployRouterService) HandleDeployAlert(ctx restate.Context, ev DeployAlertEvent) error {
	ev.Event = strings.TrimSpace(ev.Event)
	ev.Repo = strings.TrimSpace(ev.Repo)
	ev.CommitSHA = strings.TrimSpace(ev.CommitSHA)
	if ev.Event == "" {
		return restate.ToTerminalError(errDeployRouterMissingEvent, restate.WithErrorCode(http.StatusBadRequest))
	}
	hasInvolved := ev.InvolvedObject != nil && strings.TrimSpace(ev.InvolvedObject.Name) != ""
	if ev.Repo == "" && !hasInvolved {
		return restate.ToTerminalError(errDeployRouterMissingTarget, restate.WithErrorCode(http.StatusBadRequest))
	}

	if ev.Repo == "" && hasInvolved {
		if s.kube != nil {
			resolved, kerr := journaledKubeFor(ctx, s.kube).ResolveFluxSourceRepo(ctx, *ev.InvolvedObject)
			if kerr != nil {
				slog.WarnContext(ctx, "[prstate] PRDeployRouter failed resolving Flux source repo",
					"kind", ev.InvolvedObject.Kind, "namespace", ev.InvolvedObject.Namespace, "name", ev.InvolvedObject.Name, "error", kerr.Error())
				return nil
			}
			ev.Repo = strings.TrimSpace(resolved)
		}
		if ev.Repo == "" {
			return nil
		}
	}

	if (ev.Event == "sync_success" || ev.Event == "sync_failed") && s.triggers != nil {
		s.publishFluxTrigger(ctx, ev)
	}

	if ev.PRNumber > 0 {
		restate.ObjectSend(ctx, prwire.PRObjectServiceName, prwire.PRObjectKey(ev.Repo, ev.PRNumber), prwire.PRHandlerDeployAlert).Send(ev)
		return nil
	}
	if ev.CommitSHA != "" && !prwire.IsZeroSHA(ev.CommitSHA) {
		restate.ObjectSend(ctx, prwire.RepoObjectServiceName, prwire.RepoObjectKey(ev.Repo), prwire.RepoHandlerDeployAlertBySHA).Send(ev)
	}
	return nil
}

func (s *PRDeployRouterService) publishFluxTrigger(ctx restate.Context, ev DeployAlertEvent) {
	cleanEvent := pubsub.SanitizeSubjectToken(ev.Event)
	subject := "aerial.events.flux." + cleanEvent
	contextHeader := fmt.Sprintf("Flux git sync %s for %s", ev.Event, ev.Repo)
	if details := strings.TrimSpace(ev.Details); details != "" {
		contextHeader = fmt.Sprintf("Flux git sync %s for %s: %s", ev.Event, ev.Repo, details)
	}
	eventID := fmt.Sprintf("flux:%s:%s:%s:%s", cleanEvent, ev.Repo, ev.CommitSHA, strings.TrimSpace(ev.JobName))
	msgID := fmt.Sprintf("event:flux:%s:%s", cleanEvent, eventID)

	_, _ = restate.Run(ctx, func(rc restate.RunContext) (restate.Void, error) {
		ext := pubsub.ExternalEvent{
			EventID:       eventID,
			Source:        "flux",
			EventType:     ev.Event,
			Targets:       []string{ev.Repo},
			ContextHeader: contextHeader,
			OccurredAt:    time.Now().UTC(),
		}
		if err := s.triggers.PublishFluxTrigger(rc, subject, msgID, ext); err != nil {
			slog.WarnContext(rc, "[prstate] PRDeployRouter failed publishing Flux trigger", "subject", subject, "repo", ev.Repo, "error", err)
		}
		return restate.Void{}, nil
	}, restate.WithName("publish-flux-trigger"))
}
