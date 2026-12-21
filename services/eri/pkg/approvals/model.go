package approvals

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/agent"
	"github.com/azylman/aerial/pkg/strutil"
)

const (
	errDomain    = "eri.approvals"
	defaultAgent = "aerial"

	StatusPending   = "pending"
	StatusScheduled = "scheduled"
	StatusExecuting = "executing"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
	StatusExpired   = "expired"

	StylePrimary   = "primary"
	StyleSecondary = "secondary"
	StyleSuccess   = "success"
	StyleDanger    = "danger"

	OutputModeNone      = "none"
	OutputModeRaw       = "raw"
	OutputModeSummarize = "summarize"

	MinOptions          = 1
	MaxOptions          = 10
	MaxOptionIDLen      = 24
	MaxLabelLen         = 80
	MaxActionsPerOption = 10
	DefaultTTLSeconds   = 86400  // 24 hours
	MaxTTLSeconds       = 604800 // 7 days
	MaxDelaySeconds     = 604800 // 7 days
	MaxActionArgsBytes  = 64 * 1024
	MaxTitleLen         = 200
	MaxSummaryLen       = 2000
	MaxWakePromptLen    = 4000

	customIDPrefix = "act:choose:"
)

var (
	optionIDPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,23}$`)
	approvalIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)
	channelIDPattern  = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
)

// ApprovalAction describes a single MCP tool invocation executed when an option is chosen.
type ApprovalAction struct {
	Server    string         `json:"server"`
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

// ApprovalOption describes a single clickable choice on an approval card.
type ApprovalOption struct {
	ID           string           `json:"id"`
	Label        string           `json:"label"`
	Style        string           `json:"style,omitempty"`
	Summary      string           `json:"summary,omitempty"`
	Actions      []ApprovalAction `json:"actions,omitempty"`
	WakePrompt   string           `json:"wake_prompt,omitempty"`
	DelaySeconds int              `json:"delay_seconds,omitempty"`
}

// ActionResult captures the outcome of executing one ApprovalAction.
type ActionResult struct {
	Server     string `json:"server"`
	Tool       string `json:"tool"`
	OK         bool   `json:"ok"`
	Output     string `json:"output,omitempty"`
	Error      string `json:"error,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

// Approval is the canonical domain model for an action approval record.
type Approval struct {
	ID             string           `json:"id"`
	Agent          string           `json:"agent"`
	ChannelID      string           `json:"channel_id"`
	MessageID      string           `json:"message_id,omitempty"`
	Title          string           `json:"title"`
	Summary        string           `json:"summary,omitempty"`
	Options        []ApprovalOption `json:"options"`
	OutputMode     string           `json:"output_mode,omitempty"`
	Status         string           `json:"status"`
	Generation     int              `json:"generation"`
	TTLSeconds     int              `json:"ttl_seconds,omitempty"`
	ExpiresAt      *time.Time       `json:"expires_at,omitempty"`
	ChosenOptionID string           `json:"chosen_option_id,omitempty"`
	ChosenLabel    string           `json:"chosen_label,omitempty"`
	DecidedBy      string           `json:"decided_by,omitempty"`
	DecidedAt      *time.Time       `json:"decided_at,omitempty"`
	ScheduledFor   *time.Time       `json:"scheduled_for,omitempty"`
	Results        []ActionResult   `json:"results,omitempty"`
	ErrorMessage   string           `json:"error_message,omitempty"`
	TurnID         string           `json:"turn_id,omitempty"`
	CreatedAt      time.Time        `json:"created_at"`
	UpdatedAt      time.Time        `json:"updated_at"`
}

// StageRequest is the input payload for staging a new approval card.
type StageRequest struct {
	ID             string           `json:"id,omitempty"`
	IdempotencyKey string           `json:"idempotency_key,omitempty"`
	Agent          string           `json:"agent,omitempty"`
	ChannelID      string           `json:"channel_id"`
	Title          string           `json:"title"`
	Summary        string           `json:"summary,omitempty"`
	Options        []ApprovalOption `json:"options"`
	OutputMode     string           `json:"output_mode,omitempty"`
	TTLSeconds     int              `json:"ttl_seconds,omitempty"`
	TurnID         string           `json:"turn_id,omitempty"`
}

// ChooseRequest is the input payload when an admin clicks an approval option.
type ChooseRequest struct {
	ApprovalID          string `json:"approval_id"`
	OptionID            string `json:"option_id"`
	DecidedBy           string `json:"decided_by"`
	SkipInitialCardSync bool   `json:"skip_initial_card_sync,omitempty"`
}

// CancelRequest is the input payload for cancelling a pending approval.
type CancelRequest struct {
	ApprovalID string `json:"approval_id"`
	DecidedBy  string `json:"decided_by,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// NormalizeAgent returns the normalized agent identifier, defaulting to "aerial".
func NormalizeAgent(agentName string) string {
	return strutil.FirstNonEmpty(agent.Normalize(agentName), defaultAgent)
}

// NormalizeTTLSeconds returns DefaultTTLSeconds when ttl is 0, and returns ttl
// unchanged otherwise so callers still reject negative values or values above MaxTTLSeconds.
func NormalizeTTLSeconds(ttl int) int {
	if ttl == 0 {
		return DefaultTTLSeconds
	}
	return ttl
}

// IsTerminalStatus reports whether status is a terminal approval lifecycle state.
func IsTerminalStatus(status string) bool {
	switch status {
	case StatusCompleted, StatusFailed, StatusCancelled, StatusExpired:
		return true
	default:
		return false
	}
}

// IsValidStyle reports whether style is one of the allowed Discord button styles.
func IsValidStyle(style string) bool {
	switch style {
	case StylePrimary, StyleSecondary, StyleSuccess, StyleDanger:
		return true
	default:
		return false
	}
}

// NormalizeOutputMode trims and lowercases mode, mapping empty string to OutputModeNone.
func NormalizeOutputMode(mode string) string {
	norm := strings.ToLower(strings.TrimSpace(mode))
	if norm == "" {
		return OutputModeNone
	}
	return norm
}

// IsValidOutputMode reports whether mode is empty or one of the supported output modes.
func IsValidOutputMode(mode string) bool {
	switch NormalizeOutputMode(mode) {
	case OutputModeNone, OutputModeRaw, OutputModeSummarize:
		return true
	default:
		return false
	}
}

// ValidateApprovalID checks that an approval ID is a valid UUID or safe slug without slashes or control chars.
func ValidateApprovalID(id string) error {
	if !approvalIDPattern.MatchString(id) {
		return oops.In(errDomain).Errorf("invalid approval_id %q", id)
	}
	return nil
}

// ValidateOptionID checks that an option ID matches ^[a-z0-9][a-z0-9_-]{0,23}$.
func ValidateOptionID(id string) error {
	if !optionIDPattern.MatchString(id) {
		return oops.In(errDomain).Errorf("invalid option_id %q", id)
	}
	return nil
}

// ValidateChannelID checks that a Discord channel ID is non-empty and free of unsafe characters.
func ValidateChannelID(channelID string) error {
	if !channelIDPattern.MatchString(channelID) {
		return oops.In(errDomain).Errorf("invalid channel_id %q", channelID)
	}
	return nil
}

// Validate checks all input bounds on a StageRequest.
func (r StageRequest) Validate() error {
	if err := ValidateChannelID(r.ChannelID); err != nil {
		return err
	}
	title := strings.TrimSpace(r.Title)
	if title == "" || utf8.RuneCountInString(title) > MaxTitleLen {
		return oops.In(errDomain).Errorf("title must be between 1 and %d characters", MaxTitleLen)
	}
	if utf8.RuneCountInString(r.Summary) > MaxSummaryLen {
		return oops.In(errDomain).Errorf("summary must be at most %d characters", MaxSummaryLen)
	}
	if r.TTLSeconds < 0 || r.TTLSeconds > MaxTTLSeconds {
		return oops.In(errDomain).Errorf("ttl_seconds must be between 0 and %d", MaxTTLSeconds)
	}
	if !IsValidOutputMode(r.OutputMode) {
		return oops.In(errDomain).Errorf("invalid output_mode %q", r.OutputMode)
	}
	if r.ID != "" {
		if err := ValidateApprovalID(r.ID); err != nil {
			return err
		}
	}
	if len(r.Options) < MinOptions || len(r.Options) > MaxOptions {
		return oops.In(errDomain).Errorf("options must contain between %d and %d items", MinOptions, MaxOptions)
	}
	seenIDs := make(map[string]struct{}, len(r.Options))
	for i, opt := range r.Options {
		if err := validateOption(opt, seenIDs); err != nil {
			return oops.In(errDomain).Wrapf(err, "option[%d]", i)
		}
	}
	return nil
}

func validateOption(opt ApprovalOption, seenIDs map[string]struct{}) error {
	if err := ValidateOptionID(opt.ID); err != nil {
		return err
	}
	if _, dup := seenIDs[opt.ID]; dup {
		return oops.In(errDomain).Errorf("duplicate option_id %q", opt.ID)
	}
	seenIDs[opt.ID] = struct{}{}

	label := strings.TrimSpace(opt.Label)
	if label == "" || utf8.RuneCountInString(label) > MaxLabelLen {
		return oops.In(errDomain).Errorf("label must be between 1 and %d characters", MaxLabelLen)
	}
	style := opt.Style
	if style == "" {
		style = StyleSecondary
	}
	if !IsValidStyle(style) {
		return oops.In(errDomain).Errorf("invalid style %q", opt.Style)
	}
	if utf8.RuneCountInString(opt.WakePrompt) > MaxWakePromptLen {
		return oops.In(errDomain).Errorf("wake_prompt must be at most %d characters", MaxWakePromptLen)
	}
	if opt.DelaySeconds < 0 || opt.DelaySeconds > MaxDelaySeconds {
		return oops.In(errDomain).Errorf("delay_seconds must be between 0 and %d", MaxDelaySeconds)
	}
	if opt.DelaySeconds > 0 && len(opt.Actions) == 0 && strings.TrimSpace(opt.WakePrompt) == "" {
		return oops.In(errDomain).New("delay_seconds cannot be set on an option without actions or wake_prompt")
	}
	if len(opt.Actions) > MaxActionsPerOption {
		return oops.In(errDomain).Errorf("actions must contain at most %d items", MaxActionsPerOption)
	}
	for j, act := range opt.Actions {
		if err := validateAction(act); err != nil {
			return oops.In(errDomain).Wrapf(err, "action[%d]", j)
		}
	}
	return nil
}

func validateAction(act ApprovalAction) error {
	if strings.TrimSpace(act.Server) == "" {
		return oops.In(errDomain).New("action server is required")
	}
	if strings.TrimSpace(act.Tool) == "" {
		return oops.In(errDomain).New("action tool is required")
	}
	if len(act.Arguments) > 0 {
		raw, err := json.Marshal(act.Arguments)
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "marshal action arguments")
		}
		if len(raw) > MaxActionArgsBytes {
			return oops.In(errDomain).Errorf("action arguments exceed %d bytes", MaxActionArgsBytes)
		}
	}
	return nil
}

// Validate checks all input fields on a ChooseRequest.
func (r ChooseRequest) Validate() error {
	if err := ValidateApprovalID(r.ApprovalID); err != nil {
		return err
	}
	if err := ValidateOptionID(r.OptionID); err != nil {
		return err
	}
	if strings.TrimSpace(r.DecidedBy) == "" {
		return oops.In(errDomain).New("decided_by is required")
	}
	return nil
}

// Validate checks all input fields on a CancelRequest.
func (r CancelRequest) Validate() error {
	return ValidateApprovalID(r.ApprovalID)
}

// ApprovalIDFromKey derives a deterministic UUIDv5 approval ID from (agent, idempotencyKey).
func ApprovalIDFromKey(agentName, idempotencyKey string) string {
	input := "aerial:approval:" + NormalizeAgent(agentName) + ":" + strings.TrimSpace(idempotencyKey)
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(input)).String()
}

// CardNonce returns a deterministic 24-char lowercase hex nonce (<=25 chars, Discord's limit)
// derived from sha256(approvalID)[:12] so Discord enforce_nonce deduplicates initial card posts.
func CardNonce(approvalID string) string {
	sum := sha256.Sum256([]byte(approvalID))
	return hex.EncodeToString(sum[:12])
}

// FormatCustomID formats the Discord button custom_id for an approval option.
func FormatCustomID(approvalID, optionID string) (string, error) {
	if err := ValidateApprovalID(approvalID); err != nil {
		return "", err
	}
	if err := ValidateOptionID(optionID); err != nil {
		return "", err
	}
	return customIDPrefix + approvalID + ":" + optionID, nil
}

// ParseCustomID parses a Discord button custom_id of the form act:choose:<approval_id>:<option_id>.
func ParseCustomID(customID string) (approvalID, optionID string, ok bool) {
	if !strings.HasPrefix(customID, customIDPrefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(customID, customIDPrefix)
	parts := strings.Split(rest, ":")
	if len(parts) != 2 {
		return "", "", false
	}
	if ValidateApprovalID(parts[0]) != nil || ValidateOptionID(parts[1]) != nil {
		return "", "", false
	}
	return parts[0], parts[1], true
}
