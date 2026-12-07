package delivery

import (
	"context"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/transcriptwire"
	"github.com/azylman/aerial/services/prospera/internal/config"
	"github.com/azylman/aerial/services/prospera/internal/model"
)

const (
	transcriptAgentName = "aerial"
	transcriptSource    = "prospera"
	transcriptEngine    = "prospera"

	stepSourceUser   = "USER_EXPLICIT"
	stepSourceModel  = "MODEL"
	stepSourceSystem = "SYSTEM"

	stepTypeUserInput       = "USER_INPUT"
	stepTypePlannerResponse = "PLANNER_RESPONSE"
	stepTypeToolResponse    = "TOOL_RESPONSE"
	stepTypeSystem          = "SYSTEM"

	stepStatusDone  = "DONE"
	stepStatusError = "ERROR"
)

// BuildTranscriptSteps converts a VoiceCall's recorded TranscriptTurns into
// ordered transcriptwire.TranscriptStep entries for AERIAL_TRANSCRIPTS ingestion.
func BuildTranscriptSteps(call *model.VoiceCall) []transcriptwire.TranscriptStep {
	if call == nil || len(call.Transcript) == 0 {
		return nil
	}
	steps := make([]transcriptwire.TranscriptStep, 0, len(call.Transcript))
	for i, turn := range call.Transcript {
		step := transcriptwire.TranscriptStep{
			StepIndex: i + 1,
			Status:    stepStatusDone,
		}
		if !turn.Timestamp.IsZero() {
			step.CreatedAt = turn.Timestamp.UTC().Format(time.RFC3339Nano)
		}
		switch strings.ToLower(strings.TrimSpace(turn.Role)) {
		case roleUser, "caller", "human":
			step.Source = stepSourceUser
			step.Type = stepTypeUserInput
			step.Content = turn.Text
		case "system":
			step.Source = stepSourceSystem
			step.Type = stepTypeSystem
			step.Content = turn.Text
		case model.RoleThought:
			step.Source = stepSourceModel
			step.Type = stepTypePlannerResponse
			thought := turn.Thinking
			if thought == "" {
				thought = turn.Text
			}
			step.Thinking = thought
			step.Content = thought
		case model.RoleToolCall:
			step.Source = stepSourceModel
			step.Type = stepTypePlannerResponse
			step.ToolName = turn.ToolName
			step.Content = string(turn.ToolArgs)
			step.ToolCalls = []transcriptwire.TranscriptToolCall{
				{
					Name: turn.ToolName,
					Args: turn.ToolArgs,
					ID:   turn.ToolCallID,
				},
			}
		case model.RoleToolResult:
			step.Source = stepSourceSystem
			step.Type = stepTypeToolResponse
			step.ToolName = turn.ToolName
			if turn.ToolError != "" {
				step.Status = stepStatusError
				step.Content = turn.ToolError
			} else {
				step.Content = turn.Text
			}
		default:
			step.Source = stepSourceModel
			step.Type = stepTypePlannerResponse
			step.Content = turn.Text
		}
		steps = append(steps, step)
	}
	return steps
}

// PublishCallTranscript publishes the completed call's full transcript to
// AERIAL_TRANSCRIPTS in ordered batches. It is a no-op when no event bus is configured.
func (r *Reporter) PublishCallTranscript(ctx context.Context, call *model.VoiceCall) error {
	if r == nil || r.bus == nil || call == nil || strings.TrimSpace(call.CallID) == "" {
		return nil
	}

	fileMtime := time.Now().UTC()
	if call.EndedAt != nil && !call.EndedAt.IsZero() {
		fileMtime = call.EndedAt.UTC()
	} else if !call.UpdatedAt.IsZero() {
		fileMtime = call.UpdatedAt.UTC()
	}

	mode := model.ModeConversation
	if call.Direction == directionInbound {
		mode = model.ModeCallback
	} else if trimmed := strings.TrimSpace(call.Brief.Mode); trimmed != "" {
		mode = model.CallMode(trimmed)
	}

	var ownerInstructions []string
	if len(call.OwnerInstructions) > 0 {
		ownerInstructions = make([]string, 0, len(call.OwnerInstructions))
		for _, oi := range call.OwnerInstructions {
			if text := strings.TrimSpace(oi.Instruction); text != "" {
				ownerInstructions = append(ownerInstructions, text)
			}
		}
	}

	var numberInstructions string
	if r.cfgSrc != nil {
		if cfg := r.cfgSrc.Current(); cfg != nil {
			numberInstructions = config.LoadNumberInstructions(cfg.NumberInstructionsDir, model.RemotePartyNumber(call))
		}
	}

	base := transcriptwire.TranscriptStepBatch{
		Agent:       transcriptAgentName,
		Stack:       transcriptAgentName,
		SessionID:   call.CallID,
		ThreadID:    call.DiscordThreadID,
		Engine:      transcriptEngine,
		Source:      transcriptSource,
		FileMtime:   fileMtime,
		Reset:       true,
		Step0Prompt: model.BuildSystemPrompt(call.Brief, mode, ownerInstructions, numberInstructions),
	}

	steps := BuildTranscriptSteps(call)
	batches := transcriptwire.SplitStepBatches(base, steps)
	subject := pubsub.SubjectTranscriptsStepsForAgent(transcriptAgentName, call.CallID)
	for _, batch := range batches {
		if err := r.bus.Publish(ctx, subject, transcriptwire.MsgID(batch), batch); err != nil {
			return oops.In(errDomain).With("call_id", call.CallID).Wrapf(err, "reporter: publish call transcript for %s", call.CallID)
		}
	}
	return nil
}
