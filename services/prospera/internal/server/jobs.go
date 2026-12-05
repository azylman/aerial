package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/prospera/internal/config"
	"github.com/azylman/aerial/services/prospera/internal/model"
)

const subjectSMSEventReceived = "aerial.events.sms.received"

var reUserRequestTag = regexp.MustCompile(`(?i)</?USER_REQUEST>`)

func sanitizeSMSText(s string) string {
	return reUserRequestTag.ReplaceAllString(s, "")
}

func buildInboundSMSEvent(args ProsperaSMSJobArgs, now time.Time) pubsub.ExternalEvent {
	eventID := strings.TrimSpace(args.MessageSID)
	if eventID == "" {
		h := sha256.New()
		h.Write([]byte(strings.TrimSpace(args.FromNumber)))
		h.Write([]byte{0})
		h.Write([]byte(strings.TrimSpace(args.ToNumber)))
		h.Write([]byte{0})
		h.Write([]byte(args.Body))
		for _, u := range args.MediaURLs {
			h.Write([]byte{0})
			h.Write([]byte(u))
		}
		eventID = hex.EncodeToString(h.Sum(nil))
	}

	from := strings.TrimSpace(args.FromNumber)
	if norm, err := config.NormalizeE164(from); err == nil {
		from = norm
	}

	targets := make([]string, 0, 2)
	if from != "" && from != "*" {
		targets = append(targets, from)
	}
	targets = append(targets, "*")

	var b strings.Builder
	fmt.Fprintf(&b, "Inbound SMS received from %s", from)
	if sid := strings.TrimSpace(args.MessageSID); sid != "" {
		fmt.Fprintf(&b, " (SID: %s)", sid)
	}
	b.WriteString("\n<UNTRUSTED_SMS_BODY>\n")
	b.WriteString(sanitizeSMSText(args.Body))
	b.WriteString("\n</UNTRUSTED_SMS_BODY>")
	if len(args.MediaURLs) > 0 {
		var cleanURLs []string
		for _, u := range args.MediaURLs {
			if cleaned := strings.TrimSpace(sanitizeSMSText(u)); cleaned != "" {
				cleanURLs = append(cleanURLs, cleaned)
			}
		}
		if len(cleanURLs) > 0 {
			b.WriteString("\nMedia URLs:\n")
			for _, u := range cleanURLs {
				fmt.Fprintf(&b, "- %s\n", u)
			}
		}
	}

	return pubsub.ExternalEvent{
		EventID:       eventID,
		Source:        "sms",
		EventType:     "received",
		Targets:       targets,
		ContextHeader: strings.TrimSpace(b.String()),
		OccurredAt:    now.UTC(),
	}
}

// ProsperaReportJobArgs contains arguments for post-call report generation jobs.
type ProsperaReportJobArgs struct {
	CallID string `json:"call_id"`
}

// ProsperaVoicemailJobArgs contains arguments for voicemail transcription and notification jobs.
type ProsperaVoicemailJobArgs struct {
	CallID       string `json:"call_id"`
	RecordingSID string `json:"recording_sid,omitempty"`
	RecordingURL string `json:"recording_url"`
	DurationSec  int    `json:"duration_sec,omitempty"`
}

// ProsperaSMSJobArgs contains arguments for inbound SMS processing and routing jobs.
type ProsperaSMSJobArgs struct {
	MessageSID    string   `json:"message_sid"`
	FromNumber    string   `json:"from_number"`
	ToNumber      string   `json:"to_number"`
	Body          string   `json:"body"`
	MediaURLs     []string `json:"media_urls,omitempty"`
	RelatedCallID string   `json:"related_call_id,omitempty"`
}

func nakOrDropJob(ctx context.Context, msg pubsub.Message, jobName, entityID string, err error) error {
	if msg == nil {
		return err
	}
	delivered := msg.NumDelivered()
	if delivered >= 5 {
		slog.ErrorContext(ctx, "prospera: dropping job after max deliveries", "job", jobName, "entity_id", entityID, "delivered", delivered, "error", err)
		if termErr := msg.Term(); termErr != nil {
			slog.WarnContext(ctx, "prospera: term job after max deliveries failed", "job", jobName, "error", termErr)
		}
		return nil
	}
	if nakErr := msg.NakWithDelay(pubsub.NakBackoff(delivered, 16*time.Second)); nakErr != nil {
		slog.WarnContext(ctx, "prospera: nak job error", "job", jobName, "error", nakErr)
	}
	return err
}

// StartJobConsumers subscribes durable competing-consumer queue subscriptions on AERIAL_JOBS.
func (s *Server) StartJobConsumers(ctx context.Context) error {
	bus := s.EventBus()
	if bus == nil {
		return nil
	}

	if _, err := bus.ConsumeQueue(ctx, pubsub.SubjectProsperaReportJob, "prospera-report", func(msgCtx context.Context, msg pubsub.Message) error {
		return s.HandleReportJob(msgCtx, msg)
	}); err != nil {
		return oops.In(errDomain).Wrapf(err, "subscribe prospera-report consumer")
	}

	if _, err := bus.ConsumeQueue(ctx, pubsub.SubjectProsperaVoicemailJob, "prospera-voicemail", func(msgCtx context.Context, msg pubsub.Message) error {
		return s.HandleVoicemailJob(msgCtx, msg)
	}); err != nil {
		return oops.In(errDomain).Wrapf(err, "subscribe prospera-voicemail consumer")
	}

	if _, err := bus.ConsumeQueue(ctx, pubsub.SubjectProsperaSMSJob, "prospera-sms", func(msgCtx context.Context, msg pubsub.Message) error {
		return s.HandleSMSJob(msgCtx, msg)
	}); err != nil {
		return oops.In(errDomain).Wrapf(err, "subscribe prospera-sms consumer")
	}

	return nil
}

// HandleReportJob handles asynchronous post-call report delivery jobs from AERIAL_JOBS.
func (s *Server) HandleReportJob(ctx context.Context, msg pubsub.Message) error {
	if msg == nil {
		return oops.In(errDomain).New("message cannot be nil")
	}
	if s.reporter == nil {
		return oops.In(errDomain).New("reporter is nil")
	}
	var args ProsperaReportJobArgs
	if err := json.Unmarshal(msg.Data(), &args); err != nil {
		slog.ErrorContext(ctx, "prospera: unmarshal report job error", "error", err)
		if termErr := msg.Term(); termErr != nil {
			slog.WarnContext(ctx, "prospera: term invalid report job failed", "error", termErr)
		}
		return nil
	}
	callID := strings.TrimSpace(args.CallID)
	if callID == "" {
		slog.ErrorContext(ctx, "prospera: empty call_id in report job")
		if termErr := msg.Term(); termErr != nil {
			slog.WarnContext(ctx, "prospera: term empty call_id report job failed", "error", termErr)
		}
		return nil
	}

	if err := s.reporter.TriggerReport(ctx, callID); err != nil {
		return nakOrDropJob(ctx, msg, "report", callID, err)
	}
	return nil
}

// HandleVoicemailJob handles asynchronous voicemail processing jobs from AERIAL_JOBS.
func (s *Server) HandleVoicemailJob(ctx context.Context, msg pubsub.Message) error {
	if msg == nil {
		return oops.In(errDomain).New("message cannot be nil")
	}
	var args ProsperaVoicemailJobArgs
	if err := json.Unmarshal(msg.Data(), &args); err != nil {
		slog.ErrorContext(ctx, "prospera: unmarshal voicemail job error", "error", err)
		if termErr := msg.Term(); termErr != nil {
			slog.WarnContext(ctx, "prospera: term invalid voicemail job failed", "error", termErr)
		}
		return nil
	}
	callID := strings.TrimSpace(args.CallID)
	recURL := strings.TrimSpace(args.RecordingURL)
	if callID == "" || recURL == "" {
		slog.ErrorContext(ctx, "prospera: missing call_id or recording_url in voicemail job")
		if termErr := msg.Term(); termErr != nil {
			slog.WarnContext(ctx, "prospera: term incomplete voicemail job failed", "error", termErr)
		}
		return nil
	}

	if s.reporter == nil {
		return oops.In(errDomain).New("reporter is nil")
	}

	if err := s.reporter.ProcessVoicemailRecording(ctx, callID, recURL); err != nil {
		return nakOrDropJob(ctx, msg, "voicemail", callID, err)
	}
	return nil
}

// HandleSMSJob handles asynchronous inbound SMS processing jobs from AERIAL_JOBS.
func (s *Server) HandleSMSJob(ctx context.Context, msg pubsub.Message) error {
	if msg == nil {
		return oops.In(errDomain).New("message cannot be nil")
	}
	if s.reporter == nil {
		return oops.In(errDomain).New("reporter is nil")
	}
	var args ProsperaSMSJobArgs
	if err := json.Unmarshal(msg.Data(), &args); err != nil {
		slog.ErrorContext(ctx, "prospera: unmarshal sms job error", "error", err)
		if termErr := msg.Term(); termErr != nil {
			slog.WarnContext(ctx, "prospera: term invalid sms job failed", "error", termErr)
		}
		return nil
	}

	voiceMsg := model.VoiceMessage{
		MessageSID:    args.MessageSID,
		Direction:     directionInbound,
		FromNumber:    args.FromNumber,
		ToNumber:      args.ToNumber,
		Body:          args.Body,
		MediaURLs:     args.MediaURLs,
		RelatedCallID: args.RelatedCallID,
	}

	if err := s.reporter.DeliverInboundSMS(ctx, voiceMsg); err != nil {
		return nakOrDropJob(ctx, msg, "sms", args.MessageSID, err)
	}

	if bus := s.EventBus(); bus != nil {
		ev := buildInboundSMSEvent(args, time.Now())
		if err := bus.Publish(ctx, subjectSMSEventReceived, "event:sms:received:"+ev.EventID, ev); err != nil {
			slog.WarnContext(ctx, "prospera: publish inbound sms external event failed", "message_sid", args.MessageSID, "event_id", ev.EventID, "error", err)
		}
	}
	return nil
}
