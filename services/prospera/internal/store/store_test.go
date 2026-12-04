package store_test

import (
	"context"
	"database/sql"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/services/prospera/internal/model"
	"github.com/azylman/aerial/services/prospera/internal/store"
	"github.com/azylman/aerial/services/prospera/internal/testutil"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Main(m))
}

// seedEndedCall inserts a finished call that FK columns
// (callback_of_call_id, related_call_id) can reference.
func seedEndedCall(t *testing.T, db *sql.DB, callID string) {
	t.Helper()
	_, err := db.ExecContext(context.Background(),
		`INSERT INTO voice_calls (call_id, direction, state, from_number, to_number, ended_at)
		VALUES ($1, 'outbound', 'completed', '+15105550100', '+15105550198', NOW())`, callID)
	require.NoError(t, err, "seed call %s", callID)
}

func TestPGStore_CallLifecycle(t *testing.T) {
	t.Parallel()
	db := testutil.OpenTestDB(t)
	seedEndedCall(t, db, "call-orig")
	st := store.NewPGStore(db)
	ctx := context.Background()

	testLifecycleCreateAndFetch(ctx, t, st)
	testLifecycleBindProviderSID(ctx, t, st)
	testLifecycleUpdateStateAndTurns(ctx, t, st)
	testLifecycleInstructionsAndCompletion(ctx, t, st)
}

func testLifecycleCreateAndFetch(ctx context.Context, t *testing.T, st *store.PGStore) {
	t.Helper()
	now := time.Now().UTC()
	answered := now
	ended := now

	call := model.VoiceCall{
		CallID:           "call-123",
		Direction:        "outbound",
		State:            "initiated",
		EndReason:        "user_hangup",
		FromNumber:       "+15105550100",
		ToNumber:         "+15105550199",
		CallbackOfCallID: "call-orig",
		DiscordChannelID: "prospera",
		DiscordThreadID:  "thread-123",
		Brief: model.CallBrief{
			Task:      "Test errand",
			Approvals: "Zero spend",
		},
		OwnerInstructions: []model.OwnerInstruction{{Instruction: "start", Mode: "guidance", CreatedAt: now}},
		Transcript:        []model.TranscriptTurn{{Role: "system", Text: "init", Timestamp: now}},
		ReportStatus:      "pending",
		ReportSummary:     "summary-initial",
		StartedAt:         now,
		AnsweredAt:        &answered,
		EndedAt:           &ended,
		UpdatedAt:         now,
	}

	require.NoError(t, st.CreateOutboundCall(ctx, call, 5), "CreateOutboundCall()")

	fetched, err := st.GetCall(ctx, "call-123")
	require.NoError(t, err, "GetCall()")
	assert.Equal(t, "call-123", fetched.CallID, "GetCall() CallID")
	assert.Equal(t, "initiated", fetched.State, "GetCall() State")
	assert.Equal(t, "Test errand", fetched.Brief.Task, "GetCall() Brief.Task")
	assert.Equal(t, "call-orig", fetched.CallbackOfCallID, "expected optional fields populated")
	assert.Equal(t, "thread-123", fetched.DiscordThreadID, "expected optional fields populated")

	// Non-existent call
	_, err = st.GetCall(ctx, "non-existent")
	assert.ErrorIs(t, err, store.ErrCallNotFound, "GetCall(non-existent)")
}

func testLifecycleBindProviderSID(ctx context.Context, t *testing.T, st *store.PGStore) {
	t.Helper()
	require.NoError(t, st.BindProviderCallSID(ctx, "call-123", "CA111222333"), "BindProviderCallSID()")
	assert.ErrorIs(t, st.BindProviderCallSID(ctx, "non-existent", "CA999"), store.ErrCallNotFound, "BindProviderCallSID(non-existent)")

	fetchedBySID, err := st.GetCallByProviderSID(ctx, "CA111222333")
	require.NoError(t, err, "GetCallByProviderSID()")
	assert.Equal(t, "call-123", fetchedBySID.CallID, "GetCallByProviderSID() CallID")

	_, err = st.GetCallByProviderSID(ctx, "CA_nonexistent")
	assert.ErrorIs(t, err, store.ErrCallNotFound, "GetCallByProviderSID(non-existent)")
}

func testLifecycleUpdateStateAndTurns(ctx context.Context, t *testing.T, st *store.PGStore) {
	t.Helper()
	require.NoError(t, st.UpdateCallState(ctx, "call-123", "ringing", "", ""), "UpdateCallState(ringing)")

	require.NoError(t, st.UpdateCallState(ctx, "call-123", "in-progress", "", "human"), "UpdateCallState(in-progress)")
	updatedCall, getErr := st.GetCall(ctx, "call-123")
	require.NoError(t, getErr, "GetCall(call-123)")
	assert.Equal(t, "in-progress", updatedCall.State, "updated call State")
	assert.Equal(t, "human", updatedCall.AnsweredBy, "updated call AnsweredBy")
	assert.NotNil(t, updatedCall.AnsweredAt, "updated call AnsweredAt")

	turn1 := model.TranscriptTurn{Role: "model", Text: "Hello, this is Prospera", Timestamp: time.Now().UTC()}
	turn2 := model.TranscriptTurn{Role: "user", Text: "Hi, how can I help?", Timestamp: time.Now().UTC()}
	require.NoError(t, st.AppendTranscriptTurn(ctx, "call-123", turn1), "AppendTranscriptTurn(turn1)")
	require.NoError(t, st.AppendTranscriptTurn(ctx, "call-123", turn2), "AppendTranscriptTurn(turn2)")
	assert.ErrorIs(t, st.AppendTranscriptTurn(ctx, "non-existent", turn1), store.ErrCallNotFound, "AppendTranscriptTurn(non-existent)")

	withTurns, getErr := st.GetCall(ctx, "call-123")
	require.NoError(t, getErr, "GetCall(call-123)")
	assert.GreaterOrEqual(t, len(withTurns.Transcript), 2, "unexpected transcript turns: %+v", withTurns.Transcript)

	advanced, err := st.AdvanceLiveTranscriptCursor(ctx, "call-123", 0, 2)
	require.NoError(t, err, "AdvanceLiveTranscriptCursor(0 -> 2)")
	require.True(t, advanced, "AdvanceLiveTranscriptCursor(0 -> 2)")
	staleAdvance, err := st.AdvanceLiveTranscriptCursor(ctx, "call-123", 0, 3)
	require.NoError(t, err, "stale AdvanceLiveTranscriptCursor")
	require.False(t, staleAdvance, "stale AdvanceLiveTranscriptCursor should return false")
}

func testLifecycleInstructionsAndCompletion(ctx context.Context, t *testing.T, st *store.PGStore) {
	t.Helper()
	instr := model.OwnerInstruction{Instruction: "Ask about reservations", Mode: "guidance", CreatedAt: time.Now().UTC()}
	require.NoError(t, st.AppendOwnerInstruction(ctx, "call-123", instr), "AppendOwnerInstruction()")
	assert.ErrorIs(t, st.AppendOwnerInstruction(ctx, "non-existent", instr), store.ErrCallNotFound, "AppendOwnerInstruction(non-existent)")

	require.NoError(t, st.SetVoicemailRecording(ctx, "call-123", "https://api.twilio.com/recordings/RE123"), "SetVoicemailRecording()")
	assert.ErrorIs(t, st.SetVoicemailRecording(ctx, "non-existent", "https://url"), store.ErrCallNotFound, "SetVoicemailRecording(non-existent)")

	require.NoError(t, st.UpdateCallState(ctx, "call-123", "failed", "network_error", ""), "UpdateCallState(failed)")

	require.NoError(t, st.UpdateCallState(ctx, "call-123", "completed", "completed_normally", ""), "UpdateCallState(completed)")
	assert.ErrorIs(t, st.UpdateCallState(ctx, "non-existent", "completed", "", ""), store.ErrCallNotFound, "UpdateCallState(non-existent)")

	endedCall, getErr := st.GetCall(ctx, "call-123")
	require.NoError(t, getErr, "GetCall(call-123)")
	assert.Equal(t, "completed", endedCall.State, "ended call State")
	assert.NotNil(t, endedCall.EndedAt, "ended call EndedAt")
	assert.Equal(t, "https://api.twilio.com/recordings/RE123", endedCall.VoicemailRecordingURL, "ended call VoicemailRecordingURL")

	list, err := st.ListCalls(ctx, 0)
	require.NoError(t, err, "ListCalls()")
	assert.Len(t, list, 2, "call-123 and its seeded call-orig")
}

func TestPGStore_DefaultTimestampsAndEmptySlices(t *testing.T) {
	t.Parallel()
	st := testutil.SetUpTestStore(t)
	ctx := context.Background()

	call := model.VoiceCall{
		CallID:     "call-zero-times",
		Direction:  "inbound",
		State:      "ringing",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550199",
	}

	require.NoError(t, st.CreateInboundCall(ctx, call), "CreateInboundCall()")

	fetched, err := st.GetCall(ctx, "call-zero-times")
	require.NoError(t, err, "GetCall()")
	assert.False(t, fetched.StartedAt.IsZero(), "expected non-zero default StartedAt")
	assert.False(t, fetched.UpdatedAt.IsZero(), "expected non-zero default UpdatedAt")
	assert.Equal(t, "pending", fetched.ReportStatus, "expected default report_status")
}

func TestPGStore_ConcurrencyAndDuplicates(t *testing.T) {
	t.Parallel()
	st := testutil.SetUpTestStore(t)
	ctx := context.Background()

	call1 := model.VoiceCall{
		CallID:     "call-out-1",
		Direction:  "outbound",
		State:      "initiated",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550101",
		StartedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	require.NoError(t, st.CreateOutboundCall(ctx, call1, 1), "first CreateOutboundCall")

	call2 := model.VoiceCall{
		CallID:     "call-out-2",
		Direction:  "outbound",
		State:      "initiated",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550102",
		StartedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	assert.ErrorIs(t, st.CreateOutboundCall(ctx, call2, 1), store.ErrMaxConcurrentCalls, "CreateOutboundCall over limit")

	callDup := model.VoiceCall{
		CallID:     "call-out-dup",
		Direction:  "outbound",
		State:      "initiated",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550101",
		StartedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	assert.ErrorIs(t, st.CreateOutboundCall(ctx, callDup, 10), store.ErrDuplicateActiveDest, "CreateOutboundCall duplicate dest")

	inbound := model.VoiceCall{
		CallID:     "call-in-1",
		Direction:  "inbound",
		State:      "ringing",
		FromNumber: "+15105550999",
		ToNumber:   "+15105550100",
		StartedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	require.NoError(t, st.CreateInboundCall(ctx, inbound), "CreateInboundCall")

	require.NoError(t, st.UpdateCallState(ctx, "call-out-1", "completed", "done", ""), "UpdateCallState")
	callNew := model.VoiceCall{
		CallID:     "call-out-3",
		Direction:  "outbound",
		State:      "initiated",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550101",
		StartedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	require.NoError(t, st.CreateOutboundCall(ctx, callNew, 5), "CreateOutboundCall after completion")
}

func TestPGStore_FindRecentOutboundCall(t *testing.T) {
	t.Parallel()
	st := testutil.SetUpTestStore(t)
	ctx := context.Background()

	now := time.Now().UTC()

	c1 := model.VoiceCall{
		CallID:     "recent-call",
		Direction:  "outbound",
		State:      "completed",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550111",
		StartedAt:  now.Add(-48 * time.Hour),
		UpdatedAt:  now.Add(-48 * time.Hour),
	}
	c2 := model.VoiceCall{
		CallID:     "old-call",
		Direction:  "outbound",
		State:      "completed",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550222",
		StartedAt:  now.Add(-240 * time.Hour),
		UpdatedAt:  now.Add(-240 * time.Hour),
	}

	require.NoError(t, st.CreateInboundCall(ctx, c1), "CreateInboundCall(c1)")
	require.NoError(t, st.CreateInboundCall(ctx, c2), "CreateInboundCall(c2)")

	found, err := st.FindRecentOutboundCall(ctx, "+15105550111", 168*time.Hour)
	require.NoError(t, err, "FindRecentOutboundCall")
	if assert.NotNil(t, found, "expected recent-call") {
		assert.Equal(t, "recent-call", found.CallID)
	}

	notFound, err := st.FindRecentOutboundCall(ctx, "+15105550222", 168*time.Hour)
	require.NoError(t, err, "FindRecentOutboundCall")
	assert.Nil(t, notFound, "expected nil for 10-day old call")

	unknown, err := st.FindRecentOutboundCall(ctx, "+15105550999", 168*time.Hour)
	require.NoError(t, err, "FindRecentOutboundCall")
	assert.Nil(t, unknown, "expected nil for unknown number")
}

func TestPGStore_TransitionReportStatus(t *testing.T) {
	t.Parallel()
	st := testutil.SetUpTestStore(t)
	ctx := context.Background()

	call := model.VoiceCall{
		CallID:       "call-status-test",
		Direction:    "outbound",
		State:        "in-progress",
		FromNumber:   "+15105550100",
		ToNumber:     "+15105550199",
		ReportStatus: "pending",
		StartedAt:    time.Now().UTC(),
		UpdatedAt:    time.Now().UTC(),
	}
	require.NoError(t, st.CreateInboundCall(ctx, call), "CreateInboundCall(call)")

	ok, transErr := st.TransitionReportStatus(ctx, "call-status-test", []string{"pending"}, "processing", "")
	require.NoError(t, transErr, "TransitionReportStatus(pending -> processing)")
	require.True(t, ok, "TransitionReportStatus(pending -> processing)")

	callVM := model.VoiceCall{
		CallID:       "call-vm-test",
		Direction:    "inbound",
		State:        "completed",
		FromNumber:   "+15105550888",
		ToNumber:     "+15105550100",
		ReportStatus: "awaiting_recording",
		StartedAt:    time.Now().UTC(),
		UpdatedAt:    time.Now().UTC(),
	}
	require.NoError(t, st.CreateInboundCall(ctx, callVM), "CreateInboundCall(callVM)")

	blocked, transErr := st.TransitionReportStatus(ctx, "call-vm-test", []string{"pending"}, "processing", "")
	require.NoError(t, transErr, "blocked TransitionReportStatus")
	require.False(t, blocked, "expected blocked transition when awaiting_recording")

	uncondOk, transErr := st.TransitionReportStatus(ctx, "call-vm-test", nil, "delivered", "voicemail received")
	require.NoError(t, transErr, "unconditional transition")
	require.True(t, uncondOk, "unconditional transition")
	vmCall, getErr := st.GetCall(ctx, "call-vm-test")
	require.NoError(t, getErr, "GetCall(call-vm-test)")
	assert.Equal(t, "delivered", vmCall.ReportStatus, "ReportStatus after unconditional transition")
	assert.Equal(t, "voicemail received", vmCall.ReportSummary, "ReportSummary after unconditional transition")
}

func TestPGStore_ListUnfinishedReportCalls(t *testing.T) {
	t.Parallel()
	st := testutil.SetUpTestStore(t)
	ctx := context.Background()

	now := time.Now().UTC()

	// Initial empty check
	calls, listErr := st.ListUnfinishedReportCalls(ctx, 0)
	require.NoError(t, listErr, "ListUnfinishedReportCalls() initial")
	require.Empty(t, calls)

	ended := now
	cPending := model.VoiceCall{
		CallID:       "call-pending",
		Direction:    "outbound",
		State:        "completed",
		FromNumber:   "+15105550100",
		ToNumber:     "+15105550101",
		ReportStatus: "pending",
		StartedAt:    now.Add(-2 * time.Minute),
		EndedAt:      &ended,
		UpdatedAt:    now.Add(-2 * time.Minute),
	}
	cProcessing := model.VoiceCall{
		CallID:       "call-processing",
		Direction:    "outbound",
		State:        "completed",
		FromNumber:   "+15105550100",
		ToNumber:     "+15105550102",
		ReportStatus: "processing",
		StartedAt:    now.Add(-1 * time.Minute),
		EndedAt:      &ended,
		UpdatedAt:    now.Add(-1 * time.Minute),
	}
	cDelivered := model.VoiceCall{
		CallID:       "call-delivered",
		Direction:    "outbound",
		State:        "completed",
		FromNumber:   "+15105550100",
		ToNumber:     "+15105550103",
		ReportStatus: "delivered",
		StartedAt:    now,
		EndedAt:      &ended,
		UpdatedAt:    now,
	}
	cActive := model.VoiceCall{
		CallID:       "call-active",
		Direction:    "outbound",
		State:        "in-progress",
		FromNumber:   "+15105550100",
		ToNumber:     "+15105550104",
		ReportStatus: "pending",
		StartedAt:    now,
		UpdatedAt:    now,
	}

	for _, c := range []model.VoiceCall{cPending, cProcessing, cDelivered, cActive} {
		require.NoError(t, st.CreateInboundCall(ctx, c), "CreateInboundCall(%s)", c.CallID)
	}

	calls, listErr = st.ListUnfinishedReportCalls(ctx, 10)
	require.NoError(t, listErr, "ListUnfinishedReportCalls()")
	require.Len(t, calls, 2, "unfinished calls")
	require.Equal(t, []string{"call-pending", "call-processing"}, []string{calls[0].CallID, calls[1].CallID}, "calls order")

	// Limit test
	limited, limitErr := st.ListUnfinishedReportCalls(ctx, 1)
	require.NoError(t, limitErr, "ListUnfinishedReportCalls(limit=1)")
	require.Len(t, limited, 1, "ListUnfinishedReportCalls(limit=1)")
}

func TestPGStore_ReconcileOrphanedCalls(t *testing.T) {
	t.Parallel()
	st := testutil.SetUpTestStore(t)
	ctx := context.Background()

	now := time.Now().UTC()

	c1 := model.VoiceCall{
		CallID:     "orphan-no-sid",
		Direction:  "outbound",
		State:      "initiated",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550101",
		StartedAt:  now,
		UpdatedAt:  now,
	}
	c2 := model.VoiceCall{
		CallID:          "active-call",
		ProviderCallSID: "CA_active",
		Direction:       "outbound",
		State:           "in-progress",
		FromNumber:      "+15105550100",
		ToNumber:        "+15105550102",
		StartedAt:       now,
		UpdatedAt:       now,
	}
	c3 := model.VoiceCall{
		CallID:          "inactive-call",
		ProviderCallSID: "CA_inactive",
		Direction:       "outbound",
		State:           "in-progress",
		FromNumber:      "+15105550100",
		ToNumber:        "+15105550103",
		StartedAt:       now,
		UpdatedAt:       now,
	}
	cErr := model.VoiceCall{
		CallID:          "err-call",
		ProviderCallSID: "CA_err",
		Direction:       "outbound",
		State:           "in-progress",
		FromNumber:      "+15105550100",
		ToNumber:        "+15105550105",
		StartedAt:       now,
		UpdatedAt:       now,
	}
	ended := now
	c4 := model.VoiceCall{
		CallID:          "already-ended",
		ProviderCallSID: "CA_ended",
		Direction:       "outbound",
		State:           "completed",
		FromNumber:      "+15105550100",
		ToNumber:        "+15105550104",
		StartedAt:       now,
		EndedAt:         &ended,
		UpdatedAt:       now,
	}

	for _, c := range []model.VoiceCall{c1, c2, c3, cErr, c4} {
		require.NoError(t, st.CreateInboundCall(ctx, c), "CreateInboundCall(%s)", c.CallID)
	}

	checkActive := func(_ context.Context, providerSID string) (bool, error) {
		if providerSID == "CA_err" {
			return false, sql.ErrConnDone
		}
		if providerSID == "CA_active" {
			return true, nil
		}
		return false, nil
	}

	reconciled, err := st.ReconcileOrphanedCalls(ctx, checkActive)
	require.NoError(t, err, "ReconcileOrphanedCalls")
	assert.Equal(t, 2, reconciled, "reconciled")

	rec1, err := st.GetCall(ctx, "orphan-no-sid")
	require.NoError(t, err, "GetCall(orphan-no-sid)")
	assert.Equal(t, "failed", rec1.State, "reconciled c1 State")
	assert.Equal(t, "orphan_no_provider_sid", rec1.EndReason, "reconciled c1 EndReason")
	assert.NotNil(t, rec1.EndedAt, "reconciled c1 EndedAt")

	rec3, err := st.GetCall(ctx, "inactive-call")
	require.NoError(t, err, "GetCall(inactive-call)")
	assert.Equal(t, "completed", rec3.State, "reconciled c3 State")
	assert.Equal(t, "reconciled_orphan", rec3.EndReason, "reconciled c3 EndReason")
	assert.NotNil(t, rec3.EndedAt, "reconciled c3 EndedAt")

	act2, err := st.GetCall(ctx, "active-call")
	require.NoError(t, err, "GetCall(active-call)")
	assert.Nil(t, act2.EndedAt, "active call c2 should not be ended")
}

func TestPGStore_VoiceMessages(t *testing.T) {
	t.Parallel()
	st := testutil.SetUpTestStore(t)
	ctx := context.Background()

	msg := model.VoiceMessage{
		MessageSID:       "SM123456",
		Direction:        "inbound",
		FromNumber:       "+15105550199",
		ToNumber:         "+15105550100",
		Body:             "Booking confirmed for 7pm",
		MediaURLs:        []string{"https://media.twilio.com/img1.jpg"},
		DiscordDelivered: false,
		CreatedAt:        time.Now().UTC(),
	}

	inserted, err := st.SaveVoiceMessage(ctx, msg)
	require.NoError(t, err, "SaveVoiceMessage(new)")
	require.True(t, inserted, "SaveVoiceMessage(new) inserted")

	dupInserted, err := st.SaveVoiceMessage(ctx, msg)
	require.NoError(t, err, "SaveVoiceMessage(duplicate)")
	require.False(t, dupInserted, "SaveVoiceMessage(duplicate) dupInserted")

	// Message with empty media and zero created at
	msgZero := model.VoiceMessage{
		MessageSID: "SM777",
		Direction:  "outbound",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550199",
		Body:       "reminder",
	}
	_, err = st.SaveVoiceMessage(ctx, msgZero)
	require.NoError(t, err, "SaveVoiceMessage(msgZero)")

	msgs, listErr := st.ListVoiceMessages(ctx, 0)
	require.NoError(t, listErr, "ListVoiceMessages()")
	assert.Len(t, msgs, 2)

	require.NoError(t, st.MarkVoiceMessageDelivered(ctx, "SM123456"), "MarkVoiceMessageDelivered")
	assert.ErrorIs(t, st.MarkVoiceMessageDelivered(ctx, "non-existent"), store.ErrMessageNotFound, "MarkVoiceMessageDelivered(non-existent)")

	msgsAfter, afterErr := st.ListVoiceMessages(ctx, 10)
	require.NoError(t, afterErr, "ListVoiceMessages")
	var foundSM bool
	for _, m := range msgsAfter {
		if m.MessageSID == "SM123456" && m.DiscordDelivered {
			foundSM = true
		}
	}
	assert.True(t, foundSM, "expected SM123456 to be marked delivered: %+v", msgsAfter)

	prev, updated, err := st.UpdateVoiceMessageStatus(ctx, "SM777", "sent", "", "")
	require.NoError(t, err, "UpdateVoiceMessageStatus(sent)")
	assert.Empty(t, prev, "initial prevStatus")
	require.NotNil(t, updated, "updated message")
	assert.Equal(t, "sent", updated.DeliveryStatus, "DeliveryStatus")
	assert.Empty(t, updated.ErrorCode, "ErrorCode")

	prev, updated, err = st.UpdateVoiceMessageStatus(ctx, "SM777", "undelivered", "30034", "Message from an Unregistered Number")
	require.NoError(t, err, "UpdateVoiceMessageStatus(undelivered)")
	assert.Equal(t, "sent", prev, "prevStatus")
	require.NotNil(t, updated, "updated message")
	assert.Equal(t, "undelivered", updated.DeliveryStatus, "DeliveryStatus")
	assert.Equal(t, "30034", updated.ErrorCode, "ErrorCode")
	assert.Equal(t, "Message from an Unregistered Number", updated.ErrorMessage, "ErrorMessage")

	// Delayed non-terminal callback must not overwrite terminal status or clear error fields.
	prevLate, updatedLate, err := st.UpdateVoiceMessageStatus(ctx, "SM777", "sent", "", "")
	require.NoError(t, err, "UpdateVoiceMessageStatus(delayed sent)")
	assert.Equal(t, "undelivered", prevLate, "delayed prevStatus")
	require.NotNil(t, updatedLate, "delayed updated message")
	assert.Equal(t, "undelivered", updatedLate.DeliveryStatus, "terminal status preserved")
	assert.Equal(t, "30034", updatedLate.ErrorCode, "error code preserved")
	assert.Equal(t, "Message from an Unregistered Number", updatedLate.ErrorMessage, "error message preserved")

	prevMissing, missingMsg, err := st.UpdateVoiceMessageStatus(ctx, "SM-unknown", "failed", "30008", "Unknown error")
	require.NoError(t, err, "UpdateVoiceMessageStatus(unknown)")
	assert.Empty(t, prevMissing, "unknown prevStatus")
	assert.Nil(t, missingMsg, "unknown msg")

	msgsFinal, err := st.ListVoiceMessages(ctx, 10)
	require.NoError(t, err, "ListVoiceMessages(final)")
	var foundUpdated bool
	for _, m := range msgsFinal {
		if m.MessageSID == "SM777" {
			foundUpdated = true
			assert.Equal(t, "undelivered", m.DeliveryStatus)
			assert.Equal(t, "30034", m.ErrorCode)
			assert.Equal(t, "Message from an Unregistered Number", m.ErrorMessage)
		}
	}
	assert.True(t, foundUpdated, "expected SM777 in ListVoiceMessages")
}

func TestPGStore_DatabaseErrors(t *testing.T) {
	t.Parallel()
	db := testutil.OpenTestDB(t)
	st := store.NewPGStore(db)
	require.NoError(t, st.Close(), "Close()")
	ctx := context.Background()

	_, getErr := st.GetCall(ctx, "id")
	_, bySIDErr := st.GetCallByProviderSID(ctx, "sid")
	_, listErr := st.ListCalls(ctx, 10)
	_, recentErr := st.FindRecentOutboundCall(ctx, "+15105550100", time.Hour)
	_, cursorErr := st.AdvanceLiveTranscriptCursor(ctx, "id", 0, 1)
	_, transitionErr := st.TransitionReportStatus(ctx, "id", nil, "delivered", "")
	_, unfinishedErr := st.ListUnfinishedReportCalls(ctx, 10)
	_, reconcileErr := st.ReconcileOrphanedCalls(ctx, nil)
	_, saveErr := st.SaveVoiceMessage(ctx, model.VoiceMessage{MessageSID: "SM1"})
	_, _, updateMsgErr := st.UpdateVoiceMessageStatus(ctx, "SM1", "failed", "30034", "err")
	_, listMsgErr := st.ListVoiceMessages(ctx, 10)

	results := []struct {
		op  string
		err error
	}{
		{op: "CreateOutboundCall", err: st.CreateOutboundCall(ctx, model.VoiceCall{}, 1)},
		{op: "CreateInboundCall", err: st.CreateInboundCall(ctx, model.VoiceCall{})},
		{op: "BindProviderCallSID", err: st.BindProviderCallSID(ctx, "id", "sid")},
		{op: "GetCall", err: getErr},
		{op: "GetCallByProviderSID", err: bySIDErr},
		{op: "ListCalls", err: listErr},
		{op: "FindRecentOutboundCall", err: recentErr},
		{op: "UpdateCallState", err: st.UpdateCallState(ctx, "id", "in-progress", "", "")},
		{op: "AppendTranscriptTurn", err: st.AppendTranscriptTurn(ctx, "id", model.TranscriptTurn{})},
		{op: "AdvanceLiveTranscriptCursor", err: cursorErr},
		{op: "AppendOwnerInstruction", err: st.AppendOwnerInstruction(ctx, "id", model.OwnerInstruction{})},
		{op: "SetVoicemailRecording", err: st.SetVoicemailRecording(ctx, "id", "url")},
		{op: "TransitionReportStatus", err: transitionErr},
		{op: "ListUnfinishedReportCalls", err: unfinishedErr},
		{op: "ReconcileOrphanedCalls", err: reconcileErr},
		{op: "SaveVoiceMessage", err: saveErr},
		{op: "MarkVoiceMessageDelivered", err: st.MarkVoiceMessageDelivered(ctx, "SM1")},
		{op: "ListVoiceMessages", err: listMsgErr},
		{op: "UpdateVoiceMessageStatus", err: updateMsgErr},
	}
	for _, r := range results {
		assert.ErrorContains(t, r.err, "sql: database is closed", "%s on closed handle", r.op)
	}
}

func TestOpenDB(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		url     string
		wantErr bool
	}{
		{name: "postgres dsn opens and pings", url: pgtest.NewDSN(t), wantErr: false},
		{name: "postgres dsn with surrounding space", url: "  " + pgtest.NewDSN(t) + "\n", wantErr: false},
		{name: "empty url", url: "   ", wantErr: true},
		{name: "unsupported scheme", url: "invalid://url", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db, err := store.OpenDB(context.Background(), tc.url)
			if tc.wantErr {
				require.Error(t, err, "OpenDB(%q)", tc.url)
			} else {
				require.NoError(t, err, "OpenDB(%q)", tc.url)
			}
			if db != nil {
				_ = db.Close()
			}
		})
	}
}

func TestPGStore_EmptyJSONDefaults(t *testing.T) {
	t.Parallel()
	st := testutil.SetUpTestStore(t)
	ctx := context.Background()

	now := time.Now().UTC()
	call := model.VoiceCall{
		CallID:     "call-empty-json",
		Direction:  "inbound",
		State:      "ringing",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550199",
		StartedAt:  now,
		UpdatedAt:  now,
	}
	require.NoError(t, st.CreateInboundCall(ctx, call), "CreateInboundCall()")

	fetched, err := st.GetCall(ctx, "call-empty-json")
	require.NoError(t, err, "GetCall()")
	assert.NotNil(t, fetched.OwnerInstructions, "expected non-nil owner instructions")
	assert.NotNil(t, fetched.Transcript, "expected non-nil transcript")
	assert.Empty(t, fetched.OwnerInstructions, "expected empty owner instructions")
	assert.Empty(t, fetched.Transcript, "expected empty transcript")
}

func TestPGStore_SaveVoiceMessage_Concurrent(t *testing.T) {
	t.Parallel()
	st := testutil.SetUpTestStore(t)
	ctx := context.Background()

	const numGoroutines = 8
	var wg sync.WaitGroup
	var insertedCount int64
	concurMsg := model.VoiceMessage{
		MessageSID: "SM_CONCURRENT",
		Direction:  "inbound",
		FromNumber: "+15105550111",
		ToNumber:   "+15105550222",
		Body:       "concurrent race test",
	}
	wg.Add(numGoroutines)
	for range numGoroutines {
		go func() {
			defer wg.Done()
			ins, err := st.SaveVoiceMessage(ctx, concurMsg)
			if !assert.NoError(t, err, "SaveVoiceMessage(concur)") {
				return
			}
			if ins {
				atomic.AddInt64(&insertedCount, 1)
			}
		}()
	}
	wg.Wait()
	require.Equal(t, int64(1), insertedCount, "expected exactly 1 insert to succeed")
}

func TestPGStore_MissingCallErrorsAndFullFields(t *testing.T) {
	t.Parallel()
	db := testutil.OpenTestDB(t)
	seedEndedCall(t, db, "call-prior")
	st := store.NewPGStore(db)
	ctx := context.Background()

	now := time.Now().UTC()
	callFull := model.VoiceCall{
		CallID:                "call-full-fields",
		ProviderCallSID:       "CA-full-1",
		Direction:             "outbound",
		State:                 "completed",
		EndReason:             "normal",
		FromNumber:            "+15105550100",
		ToNumber:              "+15105550199",
		CallbackOfCallID:      "call-prior",
		DiscordChannelID:      "chan-1",
		DiscordThreadID:       "thread-1",
		AnsweredBy:            "human",
		VoicemailRecordingURL: "https://rec.wav",
		ReportSummary:         "summary text",
		AnsweredAt:            &now,
		EndedAt:               &now,
	}
	require.NoError(t, st.CreateInboundCall(ctx, callFull), "CreateInboundCall(callFull)")

	fetched, err := st.GetCall(ctx, "call-full-fields")
	require.NoError(t, err, "GetCall")
	require.Equal(t, "human", fetched.AnsweredBy, "fetched AnsweredBy")
	require.Equal(t, "https://rec.wav", fetched.VoicemailRecordingURL, "fetched VoicemailRecordingURL")
	require.Equal(t, "summary text", fetched.ReportSummary, "fetched ReportSummary")

	// Missing call operations
	missingID := "call-missing-999"
	require.ErrorIs(t, st.AppendTranscriptTurn(ctx, missingID, model.TranscriptTurn{Role: "user", Text: "hi"}), store.ErrCallNotFound, "AppendTranscriptTurn missing call")
	require.ErrorIs(t, st.AppendOwnerInstruction(ctx, missingID, model.OwnerInstruction{Instruction: "say hi"}), store.ErrCallNotFound, "AppendOwnerInstruction missing call")
	require.ErrorIs(t, st.SetVoicemailRecording(ctx, missingID, "http://rec"), store.ErrCallNotFound, "SetVoicemailRecording missing call")
	ok, err := st.AdvanceLiveTranscriptCursor(ctx, missingID, 0, 1)
	require.NoError(t, err, "AdvanceLiveTranscriptCursor missing call")
	require.False(t, ok, "AdvanceLiveTranscriptCursor missing call")
	require.ErrorIs(t, st.BindProviderCallSID(ctx, missingID, "CA-123"), store.ErrCallNotFound, "BindProviderCallSID missing call")
	require.ErrorIs(t, st.UpdateCallState(ctx, missingID, "completed", "", ""), store.ErrCallNotFound, "UpdateCallState missing call")

	require.Error(t, st.CreateInboundCall(ctx, callFull), "expected error inserting duplicate CallID in CreateInboundCall")
	callFullDupOut := callFull
	callFullDupOut.ToNumber = "+15105550998"
	require.Error(t, st.CreateOutboundCall(ctx, callFullDupOut, 5), "expected error inserting duplicate CallID in CreateOutboundCall")
}

// TestPGStore_SabotagedCallRows: JSONB only stores valid JSON, so corruption
// is well-formed JSON of the wrong shape, a sabotaged column or a constraint
// written into the test's own database.
func TestPGStore_SabotagedCallRows(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		sabotageSQL   string
		wantGetErr    string
		wantListErr   string
		wantAppendErr string
	}{
		{name: "brief not an object", sabotageSQL: `UPDATE voice_calls SET brief = '[1]'`, wantGetErr: "store: unmarshal brief", wantListErr: "store: unmarshal brief"},
		{name: "owner instructions not a list", sabotageSQL: `UPDATE voice_calls SET owner_instructions = '{}'`, wantGetErr: "store: unmarshal owner instructions", wantListErr: "store: unmarshal owner instructions", wantAppendErr: "store: unmarshal owner instructions"},
		{name: "transcript not a list", sabotageSQL: `UPDATE voice_calls SET transcript = '{}'`, wantGetErr: "store: unmarshal transcript", wantListErr: "store: unmarshal transcript"},
		{name: "cursor column unscannable", sabotageSQL: `ALTER TABLE voice_calls ALTER COLUMN live_transcript_cursor TYPE TEXT USING 'x'`, wantGetErr: "store: scan call", wantListErr: "store: scan call"},
		{name: "owner instructions column dropped", sabotageSQL: `ALTER TABLE voice_calls DROP COLUMN owner_instructions`, wantGetErr: "store: scan call", wantListErr: "store: list calls", wantAppendErr: "store: get owner instructions"},
		{name: "owner instructions append rejected", sabotageSQL: `ALTER TABLE voice_calls ADD CONSTRAINT no_instructions CHECK (jsonb_array_length(owner_instructions) = 0)`, wantAppendErr: "store: update owner instructions"},
		{name: "json null slices default empty", sabotageSQL: `UPDATE voice_calls SET transcript = 'null', owner_instructions = 'null'`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			db := testutil.OpenTestDB(t)
			st := store.NewPGStore(db)
			seed := model.VoiceCall{CallID: "corr-1", Direction: "inbound", State: "ringing", FromNumber: "+15105550100", ToNumber: "+15105550199"}
			require.NoError(t, st.CreateInboundCall(ctx, seed), "CreateInboundCall()")
			_, err := db.ExecContext(ctx, tc.sabotageSQL)
			require.NoError(t, err, "sabotage %q", tc.sabotageSQL)

			fetched, err := st.GetCall(ctx, "corr-1")
			assertErrContains(t, "GetCall", err, tc.wantGetErr)
			_, err = st.ListCalls(ctx, 10)
			assertErrContains(t, "ListCalls", err, tc.wantListErr)
			err = st.AppendOwnerInstruction(ctx, "corr-1", model.OwnerInstruction{Instruction: "hi"})
			assertErrContains(t, "AppendOwnerInstruction", err, tc.wantAppendErr)
			if tc.wantGetErr == "" {
				assert.NotNil(t, fetched.Transcript, "GetCall() Transcript")
				assert.NotNil(t, fetched.OwnerInstructions, "GetCall() OwnerInstructions")
			}
		})
	}
}

func TestPGStore_CorruptMessageJSON(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		sabotageSQL string
		wantErr     string
	}{
		{name: "media urls not a list", sabotageSQL: `UPDATE voice_messages SET media_urls = '{}'`, wantErr: "store: unmarshal media urls"},
		{name: "created at unscannable", sabotageSQL: `ALTER TABLE voice_messages ALTER COLUMN created_at TYPE TEXT USING 'not-a-timestamp'`, wantErr: "store: scan voice message"},
		{name: "json null media defaults empty", sabotageSQL: `UPDATE voice_messages SET media_urls = 'null'`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			db := testutil.OpenTestDB(t)
			seedEndedCall(t, db, "corr-1")
			st := store.NewPGStore(db)
			msg := model.VoiceMessage{MessageSID: "SM_CORR", Direction: "inbound", FromNumber: "+15105550199", ToNumber: "+15105550100", Body: "corruption probe", RelatedCallID: "corr-1"}
			_, err := st.SaveVoiceMessage(ctx, msg)
			require.NoError(t, err, "SaveVoiceMessage()")
			_, err = db.ExecContext(ctx, tc.sabotageSQL)
			require.NoError(t, err, "sabotage %q", tc.sabotageSQL)

			msgs, err := st.ListVoiceMessages(ctx, 10)
			assertErrContains(t, "ListVoiceMessages", err, tc.wantErr)
			if tc.wantErr != "" {
				return
			}
			if assert.Len(t, msgs, 1, "ListVoiceMessages()") {
				assert.NotNil(t, msgs[0].MediaURLs, "ListVoiceMessages() MediaURLs")
				assert.Equal(t, "corr-1", msgs[0].RelatedCallID, "ListVoiceMessages() RelatedCallID")
			}
		})
	}
}

// assertErrContains checks err against want: want == "" means no error.
func assertErrContains(t *testing.T, op string, err error, want string) {
	t.Helper()
	if want == "" {
		assert.NoError(t, err, "%s", op)
		return
	}
	assert.ErrorContains(t, err, want, "%s", op)
}

// rejectCommitSQL installs a deferred constraint trigger in the test's own
// database, so every transaction inserting a call fails at COMMIT.
const rejectCommitSQL = `
CREATE FUNCTION reject_commit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	RAISE EXCEPTION 'commit rejected by test trigger';
END $$;
CREATE CONSTRAINT TRIGGER reject_commit AFTER INSERT ON voice_calls
	DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_commit();`

func TestPGStore_CommitErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := testutil.OpenTestDB(t)
	st := store.NewPGStore(db)
	_, err := db.ExecContext(ctx, rejectCommitSQL)
	require.NoError(t, err, "install commit trigger")

	outbound := model.VoiceCall{CallID: "commit-out", Direction: "outbound", State: "initiated", FromNumber: "+15105550100", ToNumber: "+15105550199"}
	assertErrContains(t, "CreateOutboundCall", st.CreateOutboundCall(ctx, outbound, 5), "store: commit tx")
	inbound := model.VoiceCall{CallID: "commit-in", Direction: "inbound", State: "ringing", FromNumber: "+15105550199", ToNumber: "+15105550100"}
	assertErrContains(t, "CreateInboundCall", st.CreateInboundCall(ctx, inbound), "store: commit tx")

	calls, err := st.ListCalls(ctx, 10)
	assert.NoError(t, err, "ListCalls() after rejected commits")
	assert.Empty(t, calls, "ListCalls() after rejected commits")
}

// failOnSecondRowSQL swaps each table for a view whose key column raises on
// one row. The planner evaluates the (non-volatile) function above the sort
// and LIMIT, per emitted row, so the first row streams and the failure
// surfaces mid-iteration (rows.Err), not at Query.
const failOnSecondRowSQL = `
CREATE FUNCTION fail_on(id TEXT, bad TEXT) RETURNS TEXT LANGUAGE plpgsql STABLE AS $$
BEGIN
	IF id = bad THEN
		RAISE EXCEPTION 'iteration fault on %', id;
	END IF;
	RETURN id;
END $$;
ALTER TABLE voice_calls RENAME TO voice_calls_base;
CREATE VIEW voice_calls AS SELECT
	fail_on(call_id, 'fault-next-2') AS call_id, provider_call_sid, direction, state, end_reason,
	from_number, to_number, callback_of_call_id, discord_channel_id, discord_thread_id,
	brief, owner_instructions, transcript, live_transcript_cursor, answered_by,
	voicemail_recording_url, report_status, report_summary, started_at, answered_at,
	ended_at, updated_at
	FROM voice_calls_base;
ALTER TABLE voice_messages RENAME TO voice_messages_base;
CREATE VIEW voice_messages AS SELECT
	fail_on(message_sid, 'FAULT_NEXT_2') AS message_sid, direction, from_number, to_number, body,
	media_urls, related_call_id, discord_delivered, delivery_status, error_code, error_message, created_at
	FROM voice_messages_base;`

func TestPGStore_IterationErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := testutil.OpenTestDB(t)
	st := store.NewPGStore(db)

	now := time.Now().UTC()
	// fault-next-1 is newest and inserted first, so it is the first row both
	// in started_at DESC order and in heap order.
	for _, c := range []model.VoiceCall{
		{CallID: "fault-next-1", Direction: "inbound", State: "ringing", FromNumber: "+15105550100", ToNumber: "+15105550199", StartedAt: now},
		{CallID: "fault-next-2", Direction: "inbound", State: "ringing", FromNumber: "+15105550101", ToNumber: "+15105550199", StartedAt: now.Add(-time.Minute)},
	} {
		require.NoError(t, st.CreateInboundCall(ctx, c), "CreateInboundCall(%s)", c.CallID)
	}
	for _, m := range []model.VoiceMessage{
		{MessageSID: "FAULT_NEXT_1", Direction: "inbound", FromNumber: "+15105550199", ToNumber: "+15105550100", Body: "first", CreatedAt: now},
		{MessageSID: "FAULT_NEXT_2", Direction: "inbound", FromNumber: "+15105550199", ToNumber: "+15105550100", Body: "second", CreatedAt: now.Add(-time.Minute)},
	} {
		_, err := st.SaveVoiceMessage(ctx, m)
		require.NoError(t, err, "SaveVoiceMessage(%s)", m.MessageSID)
	}
	_, err := db.ExecContext(ctx, failOnSecondRowSQL)
	require.NoError(t, err, "install failing views")

	_, err = st.ListCalls(ctx, 10)
	assertErrContains(t, "ListCalls", err, "store: iterate calls")
	_, err = st.ListVoiceMessages(ctx, 10)
	assertErrContains(t, "ListVoiceMessages", err, "store: iterate voice messages")
	_, err = st.ReconcileOrphanedCalls(ctx, nil)
	assertErrContains(t, "ReconcileOrphanedCalls", err, "store: iterate unended calls")
}
