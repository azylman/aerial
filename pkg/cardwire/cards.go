// Package cardwire holds the wire types for Discord progress cards and checklist handoffs.
package cardwire

import (
	"strings"
	"time"

	"github.com/samber/oops"
)

const errDomain = "pkg.cardwire"

// Canonical card step stage values matching progresscard.Stage JSON encoding.
const (
	CardStagePending    = "pending"
	CardStageInProgress = "in_progress"
	CardStageDone       = "done"
	CardStageFailed     = "failed"
)

// Canonical card owner source values sent on card mutation requests.
const (
	CardSourceChecklist      = "checklist"
	CardSourceVanadisRestate = "vanadis-restate"
)

// NormalizeCardStage trims and lowercases stage, returning CardStagePending when empty
// or an error if stage is not one of the four canonical values.
func NormalizeCardStage(stage string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(stage)) {
	case "", CardStagePending:
		return CardStagePending, nil
	case CardStageInProgress:
		return CardStageInProgress, nil
	case CardStageDone:
		return CardStageDone, nil
	case CardStageFailed:
		return CardStageFailed, nil
	default:
		return "", oops.In(errDomain).Errorf("invalid card step stage %q", stage)
	}
}

// UpsertCardStep describes a single normalized step row included in an UpsertCardRequest.
type UpsertCardStep struct {
	StepKey     string     `json:"step_key"`
	Position    int        `json:"position"`
	Stage       string     `json:"stage,omitempty"`
	Badge       string     `json:"badge,omitempty"`
	Tag         string     `json:"tag,omitempty"`
	Label       string     `json:"label"`
	ProseLine   string     `json:"prose_line,omitempty"`
	ToolLine    string     `json:"tool_line,omitempty"`
	ClearLines  bool       `json:"clear_lines,omitempty"`
	LinkLabel   string     `json:"link_label,omitempty"`
	LinkURL     string     `json:"link_url,omitempty"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

// Validate checks that the step has a non-empty step_key and a valid stage.
func (s UpsertCardStep) Validate() error {
	if strings.TrimSpace(s.StepKey) == "" {
		return oops.In(errDomain).New("step_key is required")
	}
	if _, err := NormalizeCardStage(s.Stage); err != nil {
		return err
	}
	return nil
}

// UpsertCardRequest is the payload for PUT /internal/cards/{card_key}.
type UpsertCardRequest struct {
	Agent           string           `json:"agent,omitempty"`
	ChannelID       string           `json:"channel_id"`
	Header          string           `json:"header,omitempty"`
	Banner          string           `json:"banner,omitempty"`
	Summary         string           `json:"summary,omitempty"`
	AccentColor     int              `json:"accent_color,omitempty"`
	StartedAt       *time.Time       `json:"started_at,omitempty"`
	CompletedAt     *time.Time       `json:"completed_at,omitempty"`
	LegacyMessageID string           `json:"legacy_message_id,omitempty"`
	Steps           []UpsertCardStep `json:"steps,omitempty"`
	ReplaceSteps    bool             `json:"replace_steps,omitempty"`
	// PruneMissingSteps deletes existing step rows for the card whose step_key is
	// absent from Steps before upserting, preserving surviving rows' live
	// prose_line, tool_line, started_at, and completed_at via ON CONFLICT DO UPDATE.
	// Unlike ReplaceSteps, it does not wipe surviving steps.
	PruneMissingSteps bool   `json:"prune_missing_steps,omitempty"`
	Source            string `json:"source,omitempty"`
}

// Validate checks required fields and embedded steps on UpsertCardRequest.
func (r UpsertCardRequest) Validate() error {
	if strings.TrimSpace(r.ChannelID) == "" {
		return oops.In(errDomain).New("channel_id is required")
	}
	for i, step := range r.Steps {
		if err := step.Validate(); err != nil {
			return oops.In(errDomain).Wrapf(err, "steps[%d]", i)
		}
	}
	return nil
}

// UpsertCardStepRequest is the payload for PUT /internal/cards/{card_key}/steps/{step_key}.
type UpsertCardStepRequest struct {
	Position    int        `json:"position"`
	Stage       string     `json:"stage,omitempty"`
	Badge       string     `json:"badge,omitempty"`
	Tag         string     `json:"tag,omitempty"`
	Label       string     `json:"label"`
	ProseLine   string     `json:"prose_line,omitempty"`
	ToolLine    string     `json:"tool_line,omitempty"`
	LinkLabel   string     `json:"link_label,omitempty"`
	LinkURL     string     `json:"link_url,omitempty"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	Source      string     `json:"source,omitempty"`
}

// Validate checks that stage is valid if provided.
func (r UpsertCardStepRequest) Validate() error {
	if _, err := NormalizeCardStage(r.Stage); err != nil {
		return err
	}
	return nil
}

// PatchCardStepRequest is the payload for PATCH /internal/cards/{card_key}/steps/{step_key}.
// Nil pointer fields are left unchanged in Postgres so concurrent workers never clobber sibling fields.
type PatchCardStepRequest struct {
	Position    *int       `json:"position,omitempty"`
	Stage       *string    `json:"stage,omitempty"`
	Badge       *string    `json:"badge,omitempty"`
	Tag         *string    `json:"tag,omitempty"`
	Label       *string    `json:"label,omitempty"`
	ProseLine   *string    `json:"prose_line,omitempty"`
	ToolLine    *string    `json:"tool_line,omitempty"`
	LinkLabel   *string    `json:"link_label,omitempty"`
	LinkURL     *string    `json:"link_url,omitempty"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	Source      string     `json:"source,omitempty"`
}

// Validate checks that at least one patchable field is set and that Stage, if provided, is valid.
func (r PatchCardStepRequest) Validate() error {
	if r.Position == nil &&
		r.Stage == nil &&
		r.Badge == nil &&
		r.Tag == nil &&
		r.Label == nil &&
		r.ProseLine == nil &&
		r.ToolLine == nil &&
		r.LinkLabel == nil &&
		r.LinkURL == nil &&
		r.StartedAt == nil &&
		r.CompletedAt == nil {
		return oops.In(errDomain).New("at least one field must be provided")
	}
	if r.Stage != nil {
		if _, err := NormalizeCardStage(*r.Stage); err != nil {
			return err
		}
	}
	return nil
}

// SinkCardRequest is the payload for POST /internal/cards/{card_key}/sink.
type SinkCardRequest struct {
	Source string `json:"source,omitempty"`
}
