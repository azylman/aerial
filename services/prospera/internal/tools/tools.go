// Package tools owns the Prospera MCP tool handlers: the ToolHandler
// coordinator, all eight initiate/steer/end/status/list/sms/phone
// argument and output shapes, and RegisterProsperaMCPTools.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/oops"

	"github.com/azylman/aerial/services/prospera/internal/config"
	"github.com/azylman/aerial/services/prospera/internal/delivery"
	"github.com/azylman/aerial/services/prospera/internal/gemini"
	"github.com/azylman/aerial/services/prospera/internal/mediastream"
	"github.com/azylman/aerial/services/prospera/internal/model"
	"github.com/azylman/aerial/services/prospera/internal/store"
	"github.com/azylman/aerial/services/prospera/internal/twilio"
)

const errDomain = "prospera.tools"

// HeaderAerialApproved is the internal trust header injected by eri's
// ApprovalExecutor when dispatching a user-approved MCP tool call.
const HeaderAerialApproved = "X-Aerial-Approved"

type approvedCallCtxKey struct{}

// WithApprovedCall returns a derived context carrying whether the current MCP
// tool invocation has already been approved by the user.
func WithApprovedCall(ctx context.Context, approved bool) context.Context {
	return context.WithValue(ctx, approvedCallCtxKey{}, approved)
}

// IsApprovedCall reports whether ctx carries an explicit user approval marker.
func IsApprovedCall(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	approved, ok := ctx.Value(approvedCallCtxKey{}).(bool)
	return ok && approved
}

func isOutboundNumberAllowed(ctx context.Context, normTo string, cfg *config.Config) bool {
	if IsApprovedCall(ctx) {
		return true
	}
	return cfg != nil && slices.Contains(cfg.SMSReplyAllowlist, normTo)
}

const (
	serviceName         = "prospera"
	directionOutbound   = "outbound"
	reportStatusPending = "pending"
	callStateFailed     = "failed"
)

// ToolHandler coordinates execution of Prospera MCP tools.
type ToolHandler struct {
	cfgSrc     config.ConfigSource
	store      store.Store
	twilio     twilio.TwilioClient
	sessionMgr *mediastream.CallSessionManager
	reporter   *delivery.Reporter
}

// NewToolHandler creates a new ToolHandler.
func NewToolHandler(cfgSrc config.ConfigSource, st store.Store, tw twilio.TwilioClient, sessionMgr *mediastream.CallSessionManager, reporter *delivery.Reporter) *ToolHandler {
	return &ToolHandler{
		cfgSrc:     cfgSrc,
		store:      st,
		twilio:     tw,
		sessionMgr: sessionMgr,
		reporter:   reporter,
	}
}

// InitiateCallArgs defines input arguments for initiate_call.
type InitiateCallArgs struct {
	To               string          `json:"to"                           jsonschema:"Destination phone number in E.164 format (10-digit US numbers and 11-digit numbers starting with 1 are normalized; spaces, dashes, dots, slashes and parens are stripped; anything else is rejected)"`
	Message          string          `json:"message,omitempty"            jsonschema:"Opening spoken greeting or task instruction"`
	Mode             string          `json:"mode,omitempty"               jsonschema:"Operating mode: 'conversation' for interactive bidirectional dialog or 'notify' for one-way spoken announcement (default 'conversation')"`
	DTMFSequence     string          `json:"dtmf_sequence,omitempty"      jsonschema:"Optional pre-connect DTMF sequence"`
	DiscordChannelID string          `json:"discord_channel_id,omitempty" jsonschema:"Target Discord channel for transcripts and updates"`
	DiscordThreadID  string          `json:"discord_thread_id,omitempty"  jsonschema:"Target Discord thread for updates"`
	Brief            model.CallBrief `json:"brief,omitempty"              jsonschema:"Call brief defining intent and approval firewall"`
}

// InitiateCallOutput defines return payload for initiate_call.
type InitiateCallOutput struct {
	CallID          string `json:"call_id"`
	ProviderCallSID string `json:"provider_call_sid"`
	Status          string `json:"status"`
}

// SteerCallArgs defines input arguments for steer_call.
type SteerCallArgs struct {
	CallID  string `json:"call_id"        jsonschema:"Active call ID to steer"`
	Message string `json:"message"        jsonschema:"Guidance or message text to inject (max 500 chars)"`
	Mode    string `json:"mode,omitempty" jsonschema:"Steer mode: 'guidance' to instruct the assistant on behavior/strategy without speaking verbatim, or 'say' to ask the assistant to say the message out loud immediately, wording not guaranteed verbatim (default 'guidance')"`
}

// SteerCallOutput defines return payload for steer_call.
type SteerCallOutput struct {
	CallID string `json:"call_id"`
	Status string `json:"status"`
}

// EndCallArgs defines input arguments for end_call.
type EndCallArgs struct {
	CallID string `json:"call_id" jsonschema:"Call ID to hang up and terminate"`
}

// EndCallOutput defines return payload for end_call.
type EndCallOutput struct {
	CallID string `json:"call_id"`
	Status string `json:"status"`
}

// GetCallStatusArgs defines input arguments for get_call_status.
type GetCallStatusArgs struct {
	CallID string `json:"call_id" jsonschema:"Call ID to query"`
}

// GetCallStatusOutput defines return payload for get_call_status.
type GetCallStatusOutput struct {
	Call *model.VoiceCall `json:"call,omitempty"`
}

// ListCallsArgs defines input arguments for list_calls.
type ListCallsArgs struct {
	Limit int `json:"limit,omitempty" jsonschema:"Maximum calls to return (default 20, max 50; values <=0 or >50 clamp to 20)"`
}

// ListCallsOutput defines return payload for list_calls.
type ListCallsOutput struct {
	Calls []model.VoiceCall `json:"calls"`
}

// SendSMSArgs defines input arguments for send_sms.
type SendSMSArgs struct {
	To            string `json:"to"                        jsonschema:"Destination phone number in E.164 format (10-digit US numbers and 11-digit numbers starting with 1 are normalized; spaces, dashes, dots, slashes and parens are stripped; anything else is rejected)"`
	Body          string `json:"body"                      jsonschema:"Message body text. Keep concise plain ASCII text under 320 characters (2 GSM-7 segments); messages exceeding 6 segments are rejected"`
	From          string `json:"from,omitempty"            jsonschema:"Optional sender phone number in E.164 format, normalized like to; defaults to the configured from-number"`
	RelatedCallID string `json:"related_call_id,omitempty" jsonschema:"Optional associated call ID"`
}

// SendSMSOutput defines return payload for send_sms.
type SendSMSOutput struct {
	MessageSID string `json:"message_sid"`
	Status     string `json:"status"`
	Encoding   string `json:"encoding,omitempty"`
	Segments   int    `json:"segments,omitempty"`
}

// ListSMSArgs defines input arguments for list_sms.
type ListSMSArgs struct {
	Limit int `json:"limit,omitempty" jsonschema:"Maximum messages to return (default 20, max 50; values <=0 or >50 clamp to 20)"`
}

// ListSMSOutput defines return payload for list_sms.
type ListSMSOutput struct {
	Messages []model.VoiceMessage `json:"messages"`
}

// EnsurePhoneNumberArgs defines input arguments for ensure_phone_number.
type EnsurePhoneNumberArgs struct {
	AreaCode string `json:"area_code,omitempty" jsonschema:"Preferred 3-digit US area code (default 510)"`
}

// EnsurePhoneNumberOutput defines return payload for ensure_phone_number.
type EnsurePhoneNumberOutput struct {
	PhoneNumber string `json:"phone_number"`
	Status      string `json:"status"`
}

// InitiateCall executes the initiate_call tool.
func (h *ToolHandler) InitiateCall(ctx context.Context, args InitiateCallArgs) (InitiateCallOutput, error) {
	cfg := h.cfgSrc.Current()
	fromNumber := ""
	if cfg != nil {
		fromNumber = cfg.TwilioFromNumber
	}

	if strings.TrimSpace(args.Mode) != "" {
		args.Brief.Mode = strings.TrimSpace(args.Mode)
	}

	normTo, sanitizedBrief, err := model.ValidateInitiateCallArgs(args.To, fromNumber, args.Message, args.Brief)
	if err != nil {
		return InitiateCallOutput{}, oops.In(errDomain).Wrapf(err, "initiate_call: validation error")
	}
	if !isOutboundNumberAllowed(ctx, normTo, cfg) {
		return InitiateCallOutput{}, oops.In(errDomain).
			With("to", normTo).
			Errorf("initiate_call: calling %s requires user approval; stage prospera/initiate_call via approvals/stage_approval", normTo)
	}

	channelID := args.DiscordChannelID
	if channelID == "" && cfg != nil {
		channelID = cfg.DefaultDiscordChannel
	}
	if channelID == "" {
		channelID = serviceName
	}

	callID := "call-" + uuid.NewString()
	call := model.VoiceCall{
		CallID:           callID,
		Direction:        directionOutbound,
		State:            "initiated",
		FromNumber:       fromNumber,
		ToNumber:         normTo,
		DiscordChannelID: channelID,
		DiscordThreadID:  args.DiscordThreadID,
		Brief:            sanitizedBrief,
		ReportStatus:     reportStatusPending,
		StartedAt:        time.Now().UTC(),
		UpdatedAt:        time.Now().UTC(),
	}

	maxConcurrent := 5
	if cfg != nil && cfg.MaxConcurrentCalls > 0 {
		maxConcurrent = cfg.MaxConcurrentCalls
	}

	if err = h.store.CreateOutboundCall(ctx, call, maxConcurrent); err != nil {
		return InitiateCallOutput{}, oops.In(errDomain).Wrapf(err, "initiate_call: store create call")
	}

	twimlURL := ""
	statusURL := ""
	amdURL := ""
	if cfg != nil && cfg.PublicWebhookBaseURL != "" {
		baseURL := strings.TrimRight(cfg.PublicWebhookBaseURL, "/")
		twimlURL = fmt.Sprintf("%s/api/webhooks/twilio/voice?call_id=%s", baseURL, url.QueryEscape(callID))
		statusURL = fmt.Sprintf("%s/api/webhooks/twilio/status?call_id=%s", baseURL, url.QueryEscape(callID))
		amdURL = fmt.Sprintf("%s/api/webhooks/twilio/amd?call_id=%s", baseURL, url.QueryEscape(callID))
	}

	providerSID, err := h.twilio.CreateCall(ctx, twilio.CreateCallRequest{
		To:                     normTo,
		From:                   fromNumber,
		TwiMLURL:               twimlURL,
		StatusCallback:         statusURL,
		AsyncAmdStatusCallback: amdURL,
		SendDigits:             args.DTMFSequence,
		MachineDetection:       "DetectMessageEnd",
		AsyncAmd:               "true",
	})
	if err != nil {
		if updateErr := h.store.UpdateCallState(ctx, callID, callStateFailed, err.Error(), ""); updateErr != nil {
			slog.ErrorContext(ctx, "prospera: update call state failed", "error", updateErr)
		}
		return InitiateCallOutput{}, oops.In(errDomain).Wrapf(err, "initiate_call: twilio create call")
	}

	if bindErr := h.store.BindProviderCallSID(ctx, callID, providerSID); bindErr != nil {
		slog.ErrorContext(ctx, "prospera: bind provider sid failed", "error", bindErr)
	}
	return InitiateCallOutput{
		CallID:          callID,
		ProviderCallSID: providerSID,
		Status:          "initiated",
	}, nil
}

// SteerCall executes the steer_call tool.
func (h *ToolHandler) SteerCall(ctx context.Context, args SteerCallArgs) (SteerCallOutput, error) {
	callID := strings.TrimSpace(args.CallID)
	if callID == "" {
		return SteerCallOutput{}, oops.In(errDomain).Errorf("steer_call: call_id is required")
	}

	msg := strings.TrimSpace(args.Message)
	if msg == "" {
		return SteerCallOutput{}, oops.In(errDomain).Errorf("steer_call: message is required")
	}
	if len(msg) > 500 {
		return SteerCallOutput{}, oops.In(errDomain).Errorf("steer_call: message exceeds 500 characters limit")
	}

	mode := strings.TrimSpace(args.Mode)
	if mode == "" {
		mode = "guidance"
	}

	if h.sessionMgr == nil {
		return SteerCallOutput{}, oops.In(errDomain).Errorf("steer_call: session manager unavailable")
	}

	if err := h.sessionMgr.SteerCall(ctx, callID, msg, mode); err != nil {
		return SteerCallOutput{}, oops.In(errDomain).Wrapf(err, "steer_call")
	}

	return SteerCallOutput{
		CallID: callID,
		Status: "steered",
	}, nil
}

// EndCall executes the end_call tool.
func (h *ToolHandler) EndCall(ctx context.Context, args EndCallArgs) (EndCallOutput, error) {
	callID := strings.TrimSpace(args.CallID)
	if callID == "" {
		return EndCallOutput{}, oops.In(errDomain).Errorf("end_call: call_id is required")
	}

	call, err := h.store.GetCall(ctx, callID)
	if err != nil {
		return EndCallOutput{}, oops.In(errDomain).Wrapf(err, "end_call: get call")
	}
	if call == nil {
		return EndCallOutput{}, oops.In(errDomain).With("call_id", callID).Errorf("end_call: call %q not found", callID)
	}

	if h.sessionMgr != nil {
		if endErr := h.sessionMgr.EndCall(callID); endErr != nil {
			slog.ErrorContext(ctx, "prospera: session end call", "error", endErr)
		}
	}

	if call.ProviderCallSID != "" && h.twilio != nil {
		if hangupErr := h.twilio.HangupCall(ctx, call.ProviderCallSID); hangupErr != nil {
			slog.ErrorContext(ctx, "prospera: twilio hangup", "error", hangupErr)
		}
	}

	if updateErr := h.store.UpdateCallState(ctx, callID, "completed", "operator_requested", ""); updateErr != nil {
		slog.ErrorContext(ctx, "prospera: update call state", "error", updateErr)
	}

	// The Twilio status webhook for the hangup triggers the same idempotent
	// report, so a failed enqueue here is logged rather than surfaced.
	if h.reporter != nil {
		if repErr := h.reporter.TriggerReport(ctx, callID); repErr != nil {
			slog.ErrorContext(ctx, "prospera: trigger call report", "call_id", callID, "error", repErr)
		}
	}

	return EndCallOutput{
		CallID: callID,
		Status: "ended",
	}, nil
}

// GetCallStatus executes the get_call_status tool.
func (h *ToolHandler) GetCallStatus(ctx context.Context, args GetCallStatusArgs) (GetCallStatusOutput, error) {
	callID := strings.TrimSpace(args.CallID)
	if callID == "" {
		return GetCallStatusOutput{}, oops.In(errDomain).Errorf("get_call_status: call_id is required")
	}

	call, err := h.store.GetCall(ctx, callID)
	if err != nil {
		return GetCallStatusOutput{}, oops.In(errDomain).Wrapf(err, "get_call_status")
	}
	if call == nil {
		return GetCallStatusOutput{}, oops.In(errDomain).With("call_id", callID).Errorf("get_call_status: call %q not found", callID)
	}

	return GetCallStatusOutput{Call: call}, nil
}

// ListCalls executes the list_calls tool.
func (h *ToolHandler) ListCalls(ctx context.Context, args ListCallsArgs) (ListCallsOutput, error) {
	limit := args.Limit
	if limit <= 0 || limit > 50 {
		limit = 20
	}

	calls, err := h.store.ListCalls(ctx, limit)
	if err != nil {
		return ListCallsOutput{}, oops.In(errDomain).Wrapf(err, "list_calls")
	}
	if calls == nil {
		calls = []model.VoiceCall{}
	}

	return ListCallsOutput{Calls: calls}, nil
}

// SendSMS executes the send_sms tool.
func (h *ToolHandler) SendSMS(ctx context.Context, args SendSMSArgs) (SendSMSOutput, error) {
	cfg := h.cfgSrc.Current()
	normTo, err := config.NormalizeE164(args.To)
	if err != nil {
		return SendSMSOutput{}, oops.In(errDomain).Wrapf(err, "send_sms: invalid to number")
	}
	if !isOutboundNumberAllowed(ctx, normTo, cfg) {
		return SendSMSOutput{}, oops.In(errDomain).
			With("to", normTo).
			Errorf("send_sms: texting %s requires user approval; stage prospera/send_sms via approvals/stage_approval", normTo)
	}

	from := strings.TrimSpace(args.From)
	if from == "" && cfg != nil {
		from = cfg.TwilioFromNumber
	}
	if from == "" {
		return SendSMSOutput{}, oops.In(errDomain).Errorf("send_sms: from number is required")
	}
	normFrom, err := config.NormalizeE164(from)
	if err != nil {
		return SendSMSOutput{}, oops.In(errDomain).Wrapf(err, "send_sms: invalid from number")
	}

	body := NormalizeSMSBody(args.Body)
	if body == "" {
		return SendSMSOutput{}, oops.In(errDomain).Errorf("send_sms: body cannot be empty")
	}

	info := AnalyzeSMSBody(body)
	if info.Segments > MaxSMSSegments {
		if info.Encoding == smsEncodingUCS2 {
			return SendSMSOutput{}, oops.In(errDomain).
				With("encoding", info.Encoding).
				With("units", info.Units).
				With("segments", info.Segments).
				With("max_segments", MaxSMSSegments).
				Errorf("send_sms: body requires %d %s segments (%d units), exceeding max %d segments; first non-GSM-7 rune %q (U+%04X) forced UCS-2 encoding—shorten or replace non-GSM-7 characters",
					info.Segments, info.Encoding, info.Units, MaxSMSSegments, info.FirstNonGSM7, info.FirstNonGSM7)
		}
		return SendSMSOutput{}, oops.In(errDomain).
			With("encoding", info.Encoding).
			With("units", info.Units).
			With("segments", info.Segments).
			With("max_segments", MaxSMSSegments).
			Errorf("send_sms: body requires %d %s segments (%d units), exceeding max %d segments; shorten the message",
				info.Segments, info.Encoding, info.Units, MaxSMSSegments)
	}

	var statusCallback string
	if cfg != nil && strings.TrimSpace(cfg.PublicWebhookBaseURL) != "" {
		statusCallback = strings.TrimRight(strings.TrimSpace(cfg.PublicWebhookBaseURL), "/") + "/api/webhooks/twilio/sms/status"
	}

	msgSID, err := h.twilio.SendSMS(ctx, normTo, normFrom, body, statusCallback)
	if err != nil {
		return SendSMSOutput{}, oops.In(errDomain).Wrapf(err, "send_sms: twilio send error")
	}

	msg := model.VoiceMessage{
		MessageSID:       msgSID,
		Direction:        directionOutbound,
		FromNumber:       normFrom,
		ToNumber:         normTo,
		Body:             body,
		DeliveryStatus:   "queued",
		RelatedCallID:    args.RelatedCallID,
		DiscordDelivered: true,
		CreatedAt:        time.Now().UTC(),
	}
	if _, saveErr := h.store.SaveVoiceMessage(ctx, msg); saveErr != nil {
		slog.ErrorContext(ctx, "prospera: save voice message", "error", saveErr)
	}

	return SendSMSOutput{
		MessageSID: msgSID,
		Status:     "queued",
		Encoding:   info.Encoding,
		Segments:   info.Segments,
	}, nil
}

// ListSMS executes the list_sms tool.
func (h *ToolHandler) ListSMS(ctx context.Context, args ListSMSArgs) (ListSMSOutput, error) {
	limit := args.Limit
	if limit <= 0 || limit > 50 {
		limit = 20
	}

	msgs, err := h.store.ListVoiceMessages(ctx, limit)
	if err != nil {
		return ListSMSOutput{}, oops.In(errDomain).Wrapf(err, "list_sms")
	}
	if msgs == nil {
		msgs = []model.VoiceMessage{}
	}

	return ListSMSOutput{Messages: msgs}, nil
}

// EnsurePhoneNumber executes the ensure_phone_number tool.
func (h *ToolHandler) EnsurePhoneNumber(ctx context.Context, args EnsurePhoneNumberArgs) (EnsurePhoneNumberOutput, error) {
	if h.twilio == nil {
		return EnsurePhoneNumberOutput{}, oops.In(errDomain).Errorf("ensure_phone_number: twilio client unavailable")
	}

	areaCode := strings.TrimSpace(args.AreaCode)
	if areaCode == "" {
		areaCode = "510"
	}

	cfg := h.cfgSrc.Current()
	webhookBaseURL := ""
	if cfg != nil && cfg.PublicWebhookBaseURL != "" {
		webhookBaseURL = strings.TrimRight(cfg.PublicWebhookBaseURL, "/") + "/api/webhooks"
	}

	number, err := h.twilio.EnsurePhoneNumber(ctx, areaCode, webhookBaseURL)
	if err != nil {
		return EnsurePhoneNumberOutput{}, oops.In(errDomain).Wrapf(err, "ensure_phone_number")
	}

	return EnsurePhoneNumberOutput{
		PhoneNumber: number,
		Status:      "configured",
	}, nil
}

// ServerInstructions is sent on initialize so clients that defer tool schemas
// still learn the real-world side effects and call lifecycle.
const ServerInstructions = `Calls and SMS reach real people and cost money: confirm the recipient and purpose with the requester before initiate_call or send_sms.
Keep send_sms bodies to concise plain ASCII text under 320 characters (2 GSM-7 segments); messages exceeding 6 segments are rejected.
The brief's approvals default to zero spend; widen them only on explicit instruction.
Lifecycle: initiate_call returns a call_id -> get_call_status (live transcript, summary) or list_calls -> steer_call to redirect the live assistant -> end_call (hangs up and triggers the summary report).
ensure_phone_number is one-time provisioning, not a per-call step: it rewires webhooks on the account's first existing Twilio number (which may differ from the configured from-number) or, if none exists, purchases a new one (billing).`

func mustOutputSchema[T any](opts *jsonschema.ForOptions) *jsonschema.Schema {
	schema, err := jsonschema.For[T](opts)
	if err != nil {
		panic(oops.In(errDomain).Wrapf(err, "build output schema"))
	}
	return schema
}

// RegisterProsperaMCPTools registers all 8 Prospera control tools onto the given MCP server.
func RegisterProsperaMCPTools(s *mcp.Server, h *ToolHandler) {
	rawJSONSchemaOpts := &jsonschema.ForOptions{
		TypeSchemas: map[reflect.Type]*jsonschema.Schema{
			reflect.TypeFor[json.RawMessage](): {},
		},
	}
	getCallStatusOutputSchema := mustOutputSchema[GetCallStatusOutput](rawJSONSchemaOpts)
	listCallsOutputSchema := mustOutputSchema[ListCallsOutput](rawJSONSchemaOpts)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "initiate_call",
		Description: "Initiate an outbound voice call governed by a CallBrief approval firewall and bridged to Gemini Live.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args InitiateCallArgs) (*mcp.CallToolResult, InitiateCallOutput, error) {
		out, err := h.InitiateCall(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "steer_call",
		Description: "Inject guidance or direct spoken sentences into an active voice call session.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args SteerCallArgs) (*mcp.CallToolResult, SteerCallOutput, error) {
		out, err := h.SteerCall(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        gemini.EndCallToolName,
		Description: "Terminate an active phone call, hang up the provider leg, and trigger post-call summarization.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args EndCallArgs) (*mcp.CallToolResult, EndCallOutput, error) {
		out, err := h.EndCall(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:         "get_call_status",
		Description:  "Retrieve current state, live transcript, and summary report for a call by ID.",
		OutputSchema: getCallStatusOutputSchema,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args GetCallStatusArgs) (*mcp.CallToolResult, GetCallStatusOutput, error) {
		out, err := h.GetCallStatus(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:         "list_calls",
		Description:  "List recent voice calls and their current execution state.",
		OutputSchema: listCallsOutputSchema,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args ListCallsArgs) (*mcp.CallToolResult, ListCallsOutput, error) {
		out, err := h.ListCalls(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "send_sms",
		Description: "Send an outbound SMS message via Twilio and record it in Prospera storage.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args SendSMSArgs) (*mcp.CallToolResult, SendSMSOutput, error) {
		out, err := h.SendSMS(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_sms",
		Description: "List recent inbound and outbound SMS messages.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args ListSMSArgs) (*mcp.CallToolResult, ListSMSOutput, error) {
		out, err := h.ListSMS(ctx, args)
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "ensure_phone_number",
		Description: "Ensure an active Twilio phone number is provisioned and configured with Prospera webhook URLs.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args EnsurePhoneNumberArgs) (*mcp.CallToolResult, EnsurePhoneNumberOutput, error) {
		out, err := h.EnsurePhoneNumber(ctx, args)
		return nil, out, err
	})
}
