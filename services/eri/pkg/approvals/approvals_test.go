package approvals

import (
	"context"
	"database/sql"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/pkg/progresscard"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Main(m))
}

func newTestStore(t *testing.T) *SQLStore {
	t.Helper()
	db, err := sql.Open("pgx", pgtest.NewDSN(t))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	return NewSQLStore(db)
}

func validStageRequest() StageRequest {
	return StageRequest{
		Agent:      "aerial",
		ChannelID:  "123456789012345678",
		Title:      "Restart Home Assistant",
		Summary:    "Restarting HA to apply configuration updates.",
		TTLSeconds: 300,
		Options: []ApprovalOption{
			{
				ID:    "approve",
				Label: "Approve",
				Style: StyleSuccess,
				Actions: []ApprovalAction{
					{
						Server:    "homeassistant",
						Tool:      "call_service",
						Arguments: map[string]any{"domain": "homeassistant", "service": "restart"},
					},
				},
			},
			{
				ID:    "dismiss",
				Label: "Dismiss",
				Style: StyleSecondary,
			},
		},
	}
}

func stageReqWith(id, channelID, title, summary string, ttl int, opts []ApprovalOption) StageRequest {
	req := validStageRequest()
	if id != "" {
		req.ID = id
	}
	if channelID != "-" {
		req.ChannelID = channelID
	}
	if title != "-" {
		req.Title = title
	}
	if summary != "-" {
		req.Summary = summary
	}
	if ttl != -999 {
		req.TTLSeconds = ttl
	}
	if opts != nil {
		req.Options = opts
	}
	return req
}

func TestStageRequest_Validate_Fields(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		req     StageRequest
		wantErr string
	}{
		{name: "valid request", req: validStageRequest()},
		{name: "valid multibyte title within rune limit", req: stageReqWith("", "-", strings.Repeat("漢", 70), "-", -999, nil)},
		{name: "valid explicit id", req: stageReqWith("appr-123_abc", "-", "-", "-", -999, nil)},
		{name: "invalid explicit id with slash", req: stageReqWith("appr/123", "-", "-", "-", -999, nil), wantErr: "invalid approval_id"},
		{name: "invalid channel_id empty", req: stageReqWith("", "", "-", "-", -999, nil), wantErr: "invalid channel_id"},
		{name: "invalid channel_id slash", req: stageReqWith("", "123/456", "-", "-", -999, nil), wantErr: "invalid channel_id"},
		{name: "empty title", req: stageReqWith("", "-", "   ", "-", -999, nil), wantErr: "title must be between"},
		{name: "title too long", req: stageReqWith("", "-", strings.Repeat("a", MaxTitleLen+1), "-", -999, nil), wantErr: "title must be between"},
		{name: "summary too long", req: stageReqWith("", "-", "-", strings.Repeat("a", MaxSummaryLen+1), -999, nil), wantErr: "summary must be at most"},
		{name: "zero ttl valid", req: stageReqWith("", "-", "-", "-", 0, nil)},
		{name: "max ttl valid", req: stageReqWith("", "-", "-", "-", MaxTTLSeconds, nil)},
		{name: "negative ttl", req: stageReqWith("", "-", "-", "-", -1, nil), wantErr: "ttl_seconds must be between"},
		{name: "ttl exceeds max", req: stageReqWith("", "-", "-", "-", MaxTTLSeconds+1, nil), wantErr: "ttl_seconds must be between"},
		{name: "valid output_mode none", req: func() StageRequest { r := validStageRequest(); r.OutputMode = OutputModeNone; return r }()},
		{name: "valid output_mode raw", req: func() StageRequest { r := validStageRequest(); r.OutputMode = OutputModeRaw; return r }()},
		{name: "valid output_mode summarize", req: func() StageRequest { r := validStageRequest(); r.OutputMode = OutputModeSummarize; return r }()},
		{name: "invalid output_mode", req: func() StageRequest { r := validStageRequest(); r.OutputMode = "verbose"; return r }(), wantErr: "invalid output_mode"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.req.Validate()
			if tc.wantErr == "" {
				assert.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
			}
		})
	}
}

func TestStageRequest_Validate_OptionsAndActions(t *testing.T) {
	t.Parallel()

	tooManyOpts := make([]ApprovalOption, MaxOptions+1)
	for i := range tooManyOpts {
		tooManyOpts[i] = ApprovalOption{ID: "opt-" + string(rune('a'+i)), Label: "Opt"}
	}
	tooManyActions := make([]ApprovalAction, MaxActionsPerOption+1)
	for i := range tooManyActions {
		tooManyActions[i] = ApprovalAction{Server: "ha", Tool: "ping"}
	}
	largeValidArgs := map[string]any{"blob": strings.Repeat("x", 40*1024)}
	hugeArgs := map[string]any{"blob": strings.Repeat("x", MaxActionArgsBytes+10)}

	tests := []struct {
		name    string
		req     StageRequest
		wantErr string
	}{
		{name: "zero options", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{}), wantErr: "options must contain between"},
		{name: "too many options", req: stageReqWith("", "-", "-", "-", -999, tooManyOpts), wantErr: "options must contain between"},
		{name: "invalid option id uppercase", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "Approve", Label: "Approve"}}), wantErr: "invalid option_id"},
		{name: "duplicate option id", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "dup", Label: "A"}, {ID: "dup", Label: "B"}}), wantErr: "duplicate option_id"},
		{name: "empty option label", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: "  "}}), wantErr: "label must be between"},
		{name: "option label too long", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: strings.Repeat("b", MaxLabelLen+1)}}), wantErr: "label must be between"},
		{name: "invalid option style", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: "OK", Style: "rainbow"}}), wantErr: "invalid style"},
		{name: "empty style defaults valid", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: "OK", Style: ""}})},
		{name: "valid multibyte label within rune limit", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: strings.Repeat("漢", 30)}})},
		{name: "valid wake_prompt within rune limit", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: "OK", WakePrompt: strings.Repeat("漢", MaxWakePromptLen)}})},
		{name: "wake_prompt exceeds max runes", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: "OK", WakePrompt: strings.Repeat("a", MaxWakePromptLen+1)}}), wantErr: "wake_prompt must be at most"},
		{name: "too many actions", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: "OK", Actions: tooManyActions}}), wantErr: "actions must contain at most"},
		{name: "missing action server", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: "OK", Actions: []ApprovalAction{{Server: "", Tool: "t"}}}}), wantErr: "action server is required"},
		{name: "missing action tool", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: "OK", Actions: []ApprovalAction{{Server: "s", Tool: ""}}}}), wantErr: "action tool is required"},
		{name: "action arguments 40KB allowed within 64KB cap", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: "OK", Actions: []ApprovalAction{{Server: "s", Tool: "t", Arguments: largeValidArgs}}}})},
		{name: "action arguments exceed max bytes", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: "OK", Actions: []ApprovalAction{{Server: "s", Tool: "t", Arguments: hugeArgs}}}}), wantErr: "action arguments exceed"},
		{name: "delay_seconds negative rejected", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: "OK", DelaySeconds: -1, WakePrompt: "go"}}), wantErr: "delay_seconds must be between"},
		{name: "delay_seconds exceeds max rejected", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: "OK", DelaySeconds: MaxDelaySeconds + 1, WakePrompt: "go"}}), wantErr: "delay_seconds must be between"},
		{name: "delay_seconds on dismiss option rejected", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "dismiss", Label: "Dismiss", DelaySeconds: 60}}), wantErr: "delay_seconds cannot be set"},
		{name: "delay_seconds on whitespace wake_prompt rejected", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "dismiss", Label: "Dismiss", DelaySeconds: 60, WakePrompt: "   "}}), wantErr: "delay_seconds cannot be set"},
		{name: "delay_seconds valid on action option at max", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: "OK", DelaySeconds: MaxDelaySeconds, Actions: []ApprovalAction{{Server: "s", Tool: "t"}}}})},
		{name: "delay_seconds valid on wake_prompt option", req: stageReqWith("", "-", "-", "-", -999, []ApprovalOption{{ID: "ok", Label: "OK", DelaySeconds: 30, WakePrompt: "run later"}})},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.req.Validate()
			if tc.wantErr == "" {
				assert.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
			}
		})
	}
}

func TestChooseAndCancelRequest_Validate(t *testing.T) {
	t.Parallel()

	assert.NoError(t, ChooseRequest{ApprovalID: "appr-1", OptionID: "approve", DecidedBy: "12345"}.Validate())
	assert.ErrorContains(t, ChooseRequest{ApprovalID: "bad/id", OptionID: "approve", DecidedBy: "12345"}.Validate(), "invalid approval_id")
	assert.ErrorContains(t, ChooseRequest{ApprovalID: "appr-1", OptionID: "BAD", DecidedBy: "12345"}.Validate(), "invalid option_id")
	assert.ErrorContains(t, ChooseRequest{ApprovalID: "appr-1", OptionID: "approve", DecidedBy: "  "}.Validate(), "decided_by is required")

	assert.NoError(t, CancelRequest{ApprovalID: "appr-1"}.Validate())
	assert.ErrorContains(t, CancelRequest{ApprovalID: "bad:id"}.Validate(), "invalid approval_id")
}

func TestDeterministicIDsAndCustomID(t *testing.T) {
	t.Parallel()

	id1 := ApprovalIDFromKey("aerial", "turn-1:restart")
	id2 := ApprovalIDFromKey("AERIAL", " turn-1:restart ")
	id3 := ApprovalIDFromKey("alpha", "turn-1:restart")
	assert.Equal(t, id1, id2)
	assert.NotEqual(t, id1, id3)
	assert.NoError(t, ValidateApprovalID(id1))

	nonce := CardNonce(id1)
	assert.Len(t, nonce, 24)
	assert.Equal(t, nonce, CardNonce(id1))
	assert.Equal(t, strings.ToLower(nonce), nonce)

	formatted, err := FormatCustomID(id1, "approve_now")
	require.NoError(t, err)
	assert.Equal(t, "act:choose:"+id1+":approve_now", formatted)

	gotAppr, gotOpt, ok := ParseCustomID(formatted)
	assert.True(t, ok)
	assert.Equal(t, id1, gotAppr)
	assert.Equal(t, "approve_now", gotOpt)

	_, err = FormatCustomID("bad/id", "approve")
	assert.Error(t, err)
	_, err = FormatCustomID(id1, "BAD")
	assert.Error(t, err)

	invalidIDs := []string{
		"",
		"other:choose:abc:opt",
		"act:choose:abc",
		"act:choose:abc:opt:extra",
		"act:choose:abc/def:opt",
		"act:choose:abc:opt/1",
		"act:choose:abc\n:opt",
		"act:choose:abc:OPT",
	}
	for _, raw := range invalidIDs {
		_, _, ok := ParseCustomID(raw)
		assert.False(t, ok, "expected ParseCustomID(%q) to fail", raw)
	}
}

func TestStatusAndStyleHelpers(t *testing.T) {
	t.Parallel()

	assert.False(t, IsTerminalStatus(StatusPending))
	assert.False(t, IsTerminalStatus(StatusScheduled))
	assert.False(t, IsTerminalStatus(StatusExecuting))
	assert.True(t, IsTerminalStatus(StatusCompleted))
	assert.True(t, IsTerminalStatus(StatusFailed))
	assert.True(t, IsTerminalStatus(StatusCancelled))
	assert.True(t, IsTerminalStatus(StatusExpired))

	assert.True(t, IsValidStyle(StylePrimary))
	assert.True(t, IsValidStyle(StyleSecondary))
	assert.True(t, IsValidStyle(StyleSuccess))
	assert.True(t, IsValidStyle(StyleDanger))
	assert.False(t, IsValidStyle("unknown"))

	assert.Equal(t, "aerial", NormalizeAgent(""))
	assert.Equal(t, "alpha", NormalizeAgent("ALPHA"))

	assert.Equal(t, OutputModeNone, NormalizeOutputMode(""))
	assert.Equal(t, OutputModeNone, NormalizeOutputMode("  "))
	assert.Equal(t, OutputModeRaw, NormalizeOutputMode(" RAW "))
	assert.Equal(t, OutputModeSummarize, NormalizeOutputMode("Summarize"))

	assert.Equal(t, 86400, NormalizeTTLSeconds(0))
	assert.Equal(t, 300, NormalizeTTLSeconds(300))
	assert.Equal(t, MaxTTLSeconds, NormalizeTTLSeconds(MaxTTLSeconds))
	assert.Equal(t, -1, NormalizeTTLSeconds(-1))
	assert.Equal(t, MaxTTLSeconds+1, NormalizeTTLSeconds(MaxTTLSeconds+1))
}

func TestRenderCard_MultiRowAndRedaction(t *testing.T) {
	t.Parallel()

	expires := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	opts := make([]ApprovalOption, 7)
	styles := []string{StylePrimary, StyleSecondary, StyleSuccess, StyleDanger, StylePrimary, StyleSecondary, StyleSuccess}
	for i := range opts {
		opts[i] = ApprovalOption{
			ID:    "opt_" + string(rune('a'+i)),
			Label: "Option " + string(rune('A'+i)),
			Style: styles[i],
		}
	}

	fakeToken := "ghp_" + strings.Repeat("a", 36)
	appr := Approval{
		ID:         "appr-multi-1",
		ChannelID:  "ch-1",
		MessageID:  "msg-1",
		Title:      "Deploy with token " + fakeToken,
		Summary:    "Summary with secret " + fakeToken,
		Options:    opts,
		Status:     StatusPending,
		ExpiresAt:  &expires,
		Generation: 1,
	}

	send := RenderCard(appr)
	assert.Equal(t, discordgo.MessageFlagsIsComponentsV2, send.Flags)
	assert.Nil(t, send.Embeds)
	require.Len(t, send.Components, 1)
	container, ok := send.Components[0].(*discordgo.Container)
	require.True(t, ok)
	require.NotNil(t, container.AccentColor)
	assert.Equal(t, colorPending, *container.AccentColor)

	// Container layout: header, body, row1, row2, footer.
	require.Len(t, container.Components, 5)
	header, ok := container.Components[0].(*discordgo.TextDisplay)
	require.True(t, ok)
	assert.True(t, strings.HasPrefix(header.Content, "## "))
	assert.NotContains(t, header.Content, fakeToken)

	body, ok := container.Components[1].(*discordgo.TextDisplay)
	require.True(t, ok)
	assert.NotContains(t, body.Content, fakeToken)
	assert.Contains(t, body.Content, "Expires <t:")

	row1, ok := container.Components[2].(discordgo.ActionsRow)
	require.True(t, ok)
	assert.Len(t, row1.Components, 5)
	row2, ok := container.Components[3].(discordgo.ActionsRow)
	require.True(t, ok)
	assert.Len(t, row2.Components, 2)

	footer, ok := container.Components[4].(*discordgo.TextDisplay)
	require.True(t, ok)
	assert.Equal(t, "-# Pending • appr-multi-1", footer.Content)

	btn0, ok := row1.Components[0].(discordgo.Button)
	require.True(t, ok)
	assert.Equal(t, "act:choose:appr-multi-1:opt_a", btn0.CustomID)
	assert.False(t, btn0.Disabled)
	assert.Equal(t, discordgo.PrimaryButton, btn0.Style)
	assert.Nil(t, btn0.Emoji)

	// Transition to failed and verify buttons disabled, results redacted, and RenderCardEdit works.
	appr.Status = StatusFailed
	appr.ChosenOptionID = "opt_a"
	appr.ChosenLabel = "Option A"
	appr.DecidedBy = "admin-1"
	appr.ErrorMessage = "failed with " + fakeToken
	appr.Results = []ActionResult{
		{Server: "ha", Tool: "restart", OK: true, Output: "ok"},
		{Server: "ha", Tool: "verify", OK: false, Error: "err " + fakeToken},
	}

	edit := RenderCardEdit(appr)
	assert.Equal(t, "ch-1", edit.Channel)
	assert.Equal(t, "msg-1", edit.ID)
	assert.Equal(t, discordgo.MessageFlagsIsComponentsV2, edit.Flags)
	require.NotNil(t, edit.Embeds)
	assert.Nil(t, *edit.Embeds)
	require.NotNil(t, edit.Components)
	require.Len(t, *edit.Components, 1)
	editContainer, ok := (*edit.Components)[0].(*discordgo.Container)
	require.True(t, ok)
	require.NotNil(t, editContainer.AccentColor)
	assert.Equal(t, colorFailed, *editContainer.AccentColor)
	require.Len(t, editContainer.Components, 5)

	editBody, ok := editContainer.Components[1].(*discordgo.TextDisplay)
	require.True(t, ok)
	assert.Contains(t, editBody.Content, "**Choice:** Option A (by admin-1)")
	assert.Contains(t, editBody.Content, "✓ `ha/restart`")
	assert.NotContains(t, editBody.Content, "`ha/restart`: ok")
	assert.Contains(t, editBody.Content, "✕ `ha/verify`:")
	assert.NotContains(t, editBody.Content, fakeToken)

	// Custom progresscard Application Emojis override Unicode fallbacks.
	customEmojis := progresscard.NewEmojiSet(map[string]string{
		progresscard.BadgeDone:   "<:ae_done_v2:111>",
		progresscard.BadgeFailed: "<:ae_failed_v2:222>",
	})
	customEdit := RenderCardEditWithEmojis(appr, customEmojis)
	require.NotNil(t, customEdit.Components)
	customContainer, ok := (*customEdit.Components)[0].(*discordgo.Container)
	require.True(t, ok)
	customBody, ok := customContainer.Components[1].(*discordgo.TextDisplay)
	require.True(t, ok)
	assert.Contains(t, customBody.Content, "<:ae_done_v2:111> `ha/restart`")
	assert.NotContains(t, customBody.Content, "`ha/restart`: ok")
	assert.Contains(t, customBody.Content, "<:ae_failed_v2:222> `ha/verify`:")
	assert.NotContains(t, customBody.Content, fakeToken)

	row1Edit, ok := editContainer.Components[2].(discordgo.ActionsRow)
	require.True(t, ok)
	btn0Edit, ok := row1Edit.Components[0].(discordgo.Button)
	require.True(t, ok)
	assert.True(t, btn0Edit.Disabled)
}

func TestRenderCardWithEmojis_NeutralButtonsAndStyleAEmojis(t *testing.T) {
	t.Parallel()

	emojis := progresscard.NewEmojiSet(map[string]string{
		progresscard.BadgeDone:      "<:ae_done_v4:101>",
		progresscard.BadgeActive:    "<:ae_active_v4:102>",
		progresscard.BadgeFailed:    "<:ae_failed_v4:105>",
		progresscard.BadgeCancelled: "<:ae_cancelled_v4:106>",
	})

	appr := Approval{
		ID:     "appr-buttons-1",
		Title:  "Deploy Refresh",
		Status: StatusPending,
		Options: []ApprovalOption{
			{ID: "approve", Label: "Approve", Style: StyleSuccess, WakePrompt: "ship it"},
			{ID: "reject", Label: "Reject", Style: StyleDanger, WakePrompt: "stop"},
			{ID: "proceed", Label: "Proceed", Style: StylePrimary, WakePrompt: "go"},
			{ID: "ignore", Label: "Ignore", Style: StyleSecondary},
			{ID: "edit", Label: "Edit Plan", Style: StyleSecondary, WakePrompt: "edit"},
		},
	}

	send := RenderCardWithEmojis(appr, emojis)
	require.Len(t, send.Components, 1)
	container, ok := send.Components[0].(*discordgo.Container)
	require.True(t, ok)
	require.Len(t, container.Components, 3)

	row, ok := container.Components[1].(discordgo.ActionsRow)
	require.True(t, ok)
	require.Len(t, row.Components, 5)

	wantButtons := []struct {
		style discordgo.ButtonStyle
		emoji *discordgo.ComponentEmoji
	}{
		{style: discordgo.SecondaryButton, emoji: &discordgo.ComponentEmoji{Name: "ae_done_v4", ID: "101"}},
		{style: discordgo.SecondaryButton, emoji: &discordgo.ComponentEmoji{Name: "ae_failed_v4", ID: "105"}},
		{style: discordgo.PrimaryButton, emoji: &discordgo.ComponentEmoji{Name: "ae_done_v4", ID: "101"}},
		{style: discordgo.SecondaryButton, emoji: &discordgo.ComponentEmoji{Name: "ae_cancelled_v4", ID: "106"}},
		{style: discordgo.SecondaryButton, emoji: nil},
	}
	for i, want := range wantButtons {
		btn, btnOK := row.Components[i].(discordgo.Button)
		require.True(t, btnOK)
		assert.Equal(t, want.style, btn.Style, "button[%d] style mismatch", i)
		assert.Equal(t, want.emoji, btn.Emoji, "button[%d] emoji mismatch", i)
	}

	// Without custom emojis, danger and success fall back to native Discord button styles.
	fallbackSend := RenderCardWithEmojis(appr, nil)
	require.Len(t, fallbackSend.Components, 1)
	fallbackContainer, ok := fallbackSend.Components[0].(*discordgo.Container)
	require.True(t, ok)
	fallbackRow, ok := fallbackContainer.Components[1].(discordgo.ActionsRow)
	require.True(t, ok)
	require.Len(t, fallbackRow.Components, 5)

	wantFallbackStyles := []discordgo.ButtonStyle{
		discordgo.SuccessButton,
		discordgo.DangerButton,
		discordgo.PrimaryButton,
		discordgo.SecondaryButton,
		discordgo.SecondaryButton,
	}
	for i, wantStyle := range wantFallbackStyles {
		btn, btnOK := fallbackRow.Components[i].(discordgo.Button)
		require.True(t, btnOK)
		assert.Equal(t, wantStyle, btn.Style, "fallback button[%d] style mismatch", i)
		assert.Nil(t, btn.Emoji, "fallback button[%d] emoji should be nil", i)
	}
}

func TestRenderCardInteractionUpdate(t *testing.T) {
	t.Parallel()

	appr := Approval{
		ID:             "appr-update-1",
		Title:          "Deploy Service",
		Summary:        "Roll out latest build",
		Status:         StatusExecuting,
		ChosenOptionID: "approve",
		ChosenLabel:    "Approve",
		DecidedBy:      "alex",
		Options: []ApprovalOption{
			{ID: "approve", Label: "Approve", Style: StyleSuccess},
			{ID: "cancel", Label: "Cancel", Style: StyleDanger},
		},
	}

	resp := RenderCardInteractionUpdate(appr)
	require.NotNil(t, resp)
	assert.Equal(t, discordgo.InteractionResponseUpdateMessage, resp.Type)
	require.NotNil(t, resp.Data)
	assert.Equal(t, discordgo.MessageFlagsIsComponentsV2, resp.Data.Flags)
	assert.Equal(t, &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}}, resp.Data.AllowedMentions)
	require.Len(t, resp.Data.Components, 1)

	container, ok := resp.Data.Components[0].(*discordgo.Container)
	require.True(t, ok)
	require.NotNil(t, container.AccentColor)
	assert.Equal(t, colorExecuting, *container.AccentColor)
}

func TestRenderCard_StatusColorsAndLabels(t *testing.T) {
	t.Parallel()

	cases := []struct {
		status string
		color  int
		label  string
	}{
		{StatusPending, colorPending, "Pending"},
		{StatusScheduled, colorExecuting, "Scheduled"},
		{StatusExecuting, colorExecuting, "Executing"},
		{StatusCompleted, colorCompleted, "Completed"},
		{StatusFailed, colorFailed, "Failed"},
		{StatusCancelled, colorCancelled, "Cancelled"},
		{StatusExpired, colorExpired, "Expired"},
		{"unknown", colorPending, "Pending"},
	}
	for _, tc := range cases {
		t.Run(tc.status, func(t *testing.T) {
			t.Parallel()
			send := RenderCard(Approval{ID: "id-1", Status: tc.status})
			require.Len(t, send.Components, 1)
			container, ok := send.Components[0].(*discordgo.Container)
			require.True(t, ok)
			require.NotNil(t, container.AccentColor)
			assert.Equal(t, tc.color, *container.AccentColor)
			require.Len(t, container.Components, 2)
			header, ok := container.Components[0].(*discordgo.TextDisplay)
			require.True(t, ok)
			assert.Equal(t, "## Action Approval", header.Content)
			footer, ok := container.Components[1].(*discordgo.TextDisplay)
			require.True(t, ok)
			assert.Equal(t, "-# "+tc.label+" • id-1", footer.Content)
		})
	}
}

func TestSQLStore_LifecycleAndGenerationGuards(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	ctx := context.Background()

	expires := time.Now().UTC().Add(5 * time.Minute).Truncate(time.Microsecond)
	staged, err := store.UpsertStaged(ctx, Approval{
		ID:         "appr-life-1",
		Agent:      "aerial",
		ChannelID:  "ch-1",
		Title:      "Restart Service",
		Summary:    "Restart summary",
		Options:    validStageRequest().Options,
		OutputMode: OutputModeSummarize,
		TTLSeconds: 300,
		ExpiresAt:  &expires,
		TurnID:     "turn-1",
	})
	require.NoError(t, err)
	assert.Equal(t, StatusPending, staged.Status)
	assert.Equal(t, OutputModeSummarize, staged.OutputMode)
	assert.Equal(t, 1, staged.Generation)
	assert.Len(t, staged.Options, 2)

	// Duplicate UpsertStaged is a no-op (ON CONFLICT DO NOTHING).
	dup, err := store.UpsertStaged(ctx, Approval{
		ID:        "appr-life-1",
		Agent:     "aerial",
		ChannelID: "ch-1",
		Title:     "Should Not Overwrite",
		Options:   validStageRequest().Options,
	})
	require.NoError(t, err)
	assert.Equal(t, "Restart Service", dup.Title)

	// RecordMessageID succeeds at gen 1.
	updated, err := store.RecordMessageID(ctx, "appr-life-1", "msg-100", 1)
	require.NoError(t, err)
	assert.True(t, updated)

	// MarkExecuting at stale gen 1 is rejected; gen 2 succeeds.
	now := time.Now().UTC().Truncate(time.Microsecond)
	updated, err = store.MarkExecuting(ctx, "appr-life-1", "approve", "Approve", "user-1", now, 1)
	require.NoError(t, err)
	assert.False(t, updated)

	updated, err = store.MarkExecuting(ctx, "appr-life-1", "approve", "Approve", "user-1", now, 2)
	require.NoError(t, err)
	assert.True(t, updated)

	// Stale RecordMessageID at gen 1 is rejected after gen 2.
	updated, err = store.RecordMessageID(ctx, "appr-life-1", "msg-stale", 1)
	require.NoError(t, err)
	assert.False(t, updated)

	// RecordOutcome at gen 3 succeeds and persists results.
	results := []ActionResult{{Server: "homeassistant", Tool: "call_service", OK: true, Output: "restarted", DurationMS: 42}}
	updated, err = store.RecordOutcome(ctx, "appr-life-1", StatusCompleted, "approve", "Approve", "user-1", now, results, "", 3)
	require.NoError(t, err)
	assert.True(t, updated)

	got, err := store.Get(ctx, "appr-life-1")
	require.NoError(t, err)
	assert.Equal(t, StatusCompleted, got.Status)
	assert.Equal(t, OutputModeSummarize, got.OutputMode)
	assert.Equal(t, 3, got.Generation)
	assert.Equal(t, "msg-100", got.MessageID)
	assert.Equal(t, "approve", got.ChosenOptionID)
	assert.Equal(t, "user-1", got.DecidedBy)
	require.Len(t, got.Results, 1)
	assert.Equal(t, "restarted", got.Results[0].Output)

	// Get missing returns ErrNotFound.
	_, err = store.Get(ctx, "does-not-exist")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestRenderCard_ScheduledTimestamp(t *testing.T) {
	t.Parallel()

	scheduledFor := time.Date(2026, 12, 22, 18, 30, 0, 0, time.UTC)
	appr := Approval{
		ID:             "appr-sched-1",
		Title:          "Restart Later",
		Status:         StatusScheduled,
		ChosenOptionID: "approve",
		ChosenLabel:    "Approve in 5m",
		DecidedBy:      "alex",
		ScheduledFor:   &scheduledFor,
		Options: []ApprovalOption{
			{ID: "approve", Label: "Approve in 5m", Style: StyleSuccess, DelaySeconds: 300},
		},
	}

	send := RenderCard(appr)
	require.Len(t, send.Components, 1)
	container, ok := send.Components[0].(*discordgo.Container)
	require.True(t, ok)
	require.NotNil(t, container.AccentColor)
	assert.Equal(t, colorExecuting, *container.AccentColor)
	require.Len(t, container.Components, 4)

	body, ok := container.Components[1].(*discordgo.TextDisplay)
	require.True(t, ok)
	assert.Contains(t, body.Content, "Scheduled for <t:1797964200:R>")
	assert.Contains(t, body.Content, "**Choice:** Approve in 5m (by alex)")

	row, ok := container.Components[2].(discordgo.ActionsRow)
	require.True(t, ok)
	require.Len(t, row.Components, 1)
	btn, ok := row.Components[0].(discordgo.Button)
	require.True(t, ok)
	assert.True(t, btn.Disabled)

	footer, ok := container.Components[3].(*discordgo.TextDisplay)
	require.True(t, ok)
	assert.Equal(t, "-# Scheduled • appr-sched-1", footer.Content)

	// Non-scheduled status must not render Scheduled for timestamp.
	appr.Status = StatusExecuting
	execSend := RenderCard(appr)
	execContainer, ok := execSend.Components[0].(*discordgo.Container)
	require.True(t, ok)
	execBody, ok := execContainer.Components[1].(*discordgo.TextDisplay)
	require.True(t, ok)
	assert.NotContains(t, execBody.Content, "Scheduled for <t:")
}

func TestSQLStore_MarkScheduledAndGenerationGuard(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	ctx := context.Background()

	_, err := store.UpsertStaged(ctx, Approval{
		ID:        "appr-sched-db-1",
		Agent:     "aerial",
		ChannelID: "ch-sched",
		Title:     "Delayed restart",
		Options: []ApprovalOption{
			{ID: "later", Label: "Later", DelaySeconds: 300, Actions: []ApprovalAction{{Server: "ha", Tool: "restart"}}},
		},
	})
	require.NoError(t, err)

	now := time.Now().UTC().Truncate(time.Microsecond)
	scheduledFor := now.Add(5 * time.Minute)

	// Stale generation 1 is rejected; generation 2 persists status and scheduled_for.
	updated, err := store.MarkScheduled(ctx, "appr-sched-db-1", "later", "Later", "user-1", now, scheduledFor, 1)
	require.NoError(t, err)
	assert.False(t, updated)

	updated, err = store.MarkScheduled(ctx, "appr-sched-db-1", "later", "Later", "user-1", now, scheduledFor, 2)
	require.NoError(t, err)
	assert.True(t, updated)

	got, err := store.Get(ctx, "appr-sched-db-1")
	require.NoError(t, err)
	assert.Equal(t, StatusScheduled, got.Status)
	assert.Equal(t, 2, got.Generation)
	assert.Equal(t, "later", got.ChosenOptionID)
	assert.Equal(t, "Later", got.ChosenLabel)
	assert.Equal(t, "user-1", got.DecidedBy)
	require.NotNil(t, got.ScheduledFor)
	assert.True(t, scheduledFor.Equal(*got.ScheduledFor))
	require.Len(t, got.Options, 1)
	assert.Equal(t, 300, got.Options[0].DelaySeconds)

	// MarkExecuting at stale gen 2 is rejected; gen 3 succeeds.
	updated, err = store.MarkExecuting(ctx, "appr-sched-db-1", "later", "Later", "user-1", now, 2)
	require.NoError(t, err)
	assert.False(t, updated)

	updated, err = store.MarkExecuting(ctx, "appr-sched-db-1", "later", "Later", "user-1", now, 3)
	require.NoError(t, err)
	assert.True(t, updated)

	got, err = store.Get(ctx, "appr-sched-db-1")
	require.NoError(t, err)
	assert.Equal(t, StatusExecuting, got.Status)
	assert.Equal(t, 3, got.Generation)
}

func TestSQLStore_CancelExpireAndList(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	ctx := context.Background()

	_, err := store.UpsertStaged(ctx, Approval{
		ID:        "appr-cancel-1",
		Agent:     "aerial",
		ChannelID: "ch-a",
		Title:     "Cancel me",
		Options:   validStageRequest().Options,
	})
	require.NoError(t, err)

	_, err = store.UpsertStaged(ctx, Approval{
		ID:        "appr-expire-1",
		Agent:     "alpha",
		ChannelID: "ch-b",
		Title:     "Expire me",
		Options:   validStageRequest().Options,
	})
	require.NoError(t, err)

	now := time.Now().UTC().Truncate(time.Microsecond)
	ok, err := store.MarkCancelled(ctx, "appr-cancel-1", "admin-1", "no longer needed", now, 2)
	require.NoError(t, err)
	assert.True(t, ok)

	ok, err = store.MarkExpired(ctx, "appr-expire-1", now, 2)
	require.NoError(t, err)
	assert.True(t, ok)

	cancelled, err := store.List(ctx, ListFilter{Agent: "aerial", Status: StatusCancelled, ChannelID: "ch-a", Limit: 10})
	require.NoError(t, err)
	require.Len(t, cancelled, 1)
	assert.Equal(t, "appr-cancel-1", cancelled[0].ID)

	expired, err := store.List(ctx, ListFilter{Agent: "alpha", Status: StatusExpired, Limit: maxLimit + 50})
	require.NoError(t, err)
	require.Len(t, expired, 1)
	assert.Equal(t, "appr-expire-1", expired[0].ID)

	all, err := store.List(ctx, ListFilter{})
	require.NoError(t, err)
	assert.Len(t, all, 2)
}

func TestRenderCard_MultibyteTruncationAndErrorPriority(t *testing.T) {
	t.Parallel()

	longResults := make([]ActionResult, 10)
	for i := range longResults {
		longResults[i] = ActionResult{
			Server: "ha",
			Tool:   "step_" + strconv.Itoa(i),
			OK:     true,
			Output: strings.Repeat("🔥漢", 150),
		}
	}

	send := RenderCard(Approval{
		ID:           "appr-utf8-1",
		Status:       StatusFailed,
		Title:        strings.Repeat("漢", MaxTitleLen+100),
		Summary:      strings.Repeat("あ", MaxSummaryLen),
		ErrorMessage: "overall execution failed",
		Results:      longResults,
		Options:      []ApprovalOption{{ID: "ok", Label: strings.Repeat("🎉", MaxLabelLen+10)}},
	})
	require.Len(t, send.Components, 1)
	container, ok := send.Components[0].(*discordgo.Container)
	require.True(t, ok)
	require.Len(t, container.Components, 4)

	header, ok := container.Components[0].(*discordgo.TextDisplay)
	require.True(t, ok)
	body, ok := container.Components[1].(*discordgo.TextDisplay)
	require.True(t, ok)
	row, ok := container.Components[2].(discordgo.ActionsRow)
	require.True(t, ok)
	footer, ok := container.Components[3].(*discordgo.TextDisplay)
	require.True(t, ok)

	assert.True(t, utf8.ValidString(header.Content))
	assert.LessOrEqual(t, utf8.RuneCountInString(header.Content), maxCardTitleLen+3)
	assert.True(t, utf8.ValidString(body.Content))
	totalRunes := utf8.RuneCountInString(header.Content) + utf8.RuneCountInString(body.Content) + utf8.RuneCountInString(footer.Content)
	assert.LessOrEqual(t, totalRunes, maxCardTextRunes)
	assert.Contains(t, body.Content, "**Error:** overall execution failed")

	btn, ok := row.Components[0].(discordgo.Button)
	require.True(t, ok)
	assert.True(t, utf8.ValidString(btn.Label))
	assert.LessOrEqual(t, utf8.RuneCountInString(btn.Label), MaxLabelLen)
}

func TestSQLStore_ListLimitClamp(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	ctx := context.Background()

	opts := validStageRequest().Options
	for i := range maxLimit + 2 {
		_, err := store.UpsertStaged(ctx, Approval{
			ID:        "appr-clamp-" + strconv.Itoa(i),
			Agent:     "clamp",
			ChannelID: "ch-clamp",
			Title:     "Clamp test",
			Options:   opts,
		})
		require.NoError(t, err)
	}

	got, err := store.List(ctx, ListFilter{Agent: "clamp", Limit: maxLimit + 50})
	require.NoError(t, err)
	assert.Len(t, got, maxLimit)
}

func TestSQLStore_ClosedPoolErrors(t *testing.T) {
	t.Parallel()
	db, err := sql.Open("pgx", pgtest.NewDSN(t))
	require.NoError(t, err)
	store := NewSQLStore(db)
	require.NoError(t, db.Close())

	ctx := context.Background()
	now := time.Now().UTC()

	_, err = store.UpsertStaged(ctx, Approval{ID: "x", ChannelID: "ch", Title: "t"})
	assert.Error(t, err)
	_, err = store.RecordMessageID(ctx, "x", "m", 1)
	assert.Error(t, err)
	_, err = store.MarkScheduled(ctx, "x", "opt", "Opt", "u", now, now.Add(time.Minute), 2)
	assert.Error(t, err)
	_, err = store.MarkExecuting(ctx, "x", "opt", "Opt", "u", now, 2)
	assert.Error(t, err)
	_, err = store.RecordOutcome(ctx, "x", StatusCompleted, "opt", "Opt", "u", now, nil, "", 3)
	assert.Error(t, err)
	_, err = store.MarkCancelled(ctx, "x", "u", "r", now, 2)
	assert.Error(t, err)
	_, err = store.MarkExpired(ctx, "x", now, 2)
	assert.Error(t, err)
	_, err = store.Get(ctx, "x")
	assert.Error(t, err)
	_, err = store.List(ctx, ListFilter{})
	assert.Error(t, err)
}
