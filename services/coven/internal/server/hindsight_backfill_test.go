package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/restatetest"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

func newHindsightBackfillHarness(t *testing.T, key string, opts ...restatetest.Option) *restatetest.ObjectHarness {
	t.Helper()
	h := restatetest.NewObjectHarness(t, key, opts...)
	h.Context.On("RandUUID").Return(uuid.MustParse("33333333-3333-3333-3333-333333333333")).Maybe()
	return h
}

func seedHindsightConvMsg(t *testing.T, db store.DBTX, m testConvMsg) {
	t.Helper()
	seedConvMsgs(t, db, m)
}

func testHindsightConfig() config.HindsightConfig {
	return config.HindsightConfig{
		Enabled:               true,
		URL:                   "http://hindsight.invalid:8888",
		BankID:                "aerial-personal",
		EngineeringBankID:     "aerial-eng",
		EngineeringChannelIDs: []string{"ch-eng"},
	}
}

func TestHindsightBackfill_StartValidationAndDefaults(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)
	s := store.NewSQLStore(db)
	seedHindsightConvMsg(t, db, testConvMsg{id: "hb-seed-1", rowID: 42, threadID: "th-1", channelID: "ch-gen", authorID: "u-1", authorName: "jordan", content: "hi", age: 2 * time.Hour})
	execSQL(t, db, `DROP TABLE extraction_watermarks`)

	bf := NewHindsightBackfill(NewWorker(WorkerConfig{
		Store:     s,
		Stack:     "aerial",
		Hindsight: testHindsightConfig(),
	}))

	invalidCases := []struct {
		name string
		req  StartHindsightBackfillRequest
	}{
		{name: "both_disabled", req: StartHindsightBackfillRequest{IncludeDiscord: new(false), IncludeEmail: new(false)}},
		{name: "negative_after_row_id", req: StartHindsightBackfillRequest{AfterRowID: -1}},
		{name: "negative_end_row_id", req: StartHindsightBackfillRequest{EndRowID: -1}},
		{name: "end_equal_after", req: StartHindsightBackfillRequest{AfterRowID: 10, EndRowID: 10}},
		{name: "end_less_than_after", req: StartHindsightBackfillRequest{AfterRowID: 10, EndRowID: 9}},
		{name: "negative_email_days", req: StartHindsightBackfillRequest{EmailDays: -1}},
		{name: "too_many_email_days", req: StartHindsightBackfillRequest{EmailDays: 366}},
		{name: "negative_email_window_days", req: StartHindsightBackfillRequest{EmailWindowDays: -1}},
		{name: "too_many_email_window_days", req: StartHindsightBackfillRequest{EmailWindowDays: 15}},
		{name: "negative_max_threads", req: StartHindsightBackfillRequest{MaxThreadsPerBatch: -1}},
		{name: "too_many_threads", req: StartHindsightBackfillRequest{MaxThreadsPerBatch: 21}},
		{name: "too_few_turns", req: StartHindsightBackfillRequest{MaxTurnsPerBatch: 9}},
		{name: "too_many_turns", req: StartHindsightBackfillRequest{MaxTurnsPerBatch: 501}},
		{name: "negative_email_batch_limit", req: StartHindsightBackfillRequest{EmailBatchLimit: -1}},
		{name: "too_many_email_batch_limit", req: StartHindsightBackfillRequest{EmailBatchLimit: 11}},
		{name: "too_small_pace", req: StartHindsightBackfillRequest{PaceSeconds: 4}},
		{name: "too_large_pace", req: StartHindsightBackfillRequest{PaceSeconds: 3601}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHindsightBackfillHarness(t, "aerial")
			_, err := bf.Start(h.ObjCtx, tc.req)
			require.Error(t, err)
			assert.Equal(t, http.StatusBadRequest, restatetest.TerminalCode(err))
		})
	}

	// Defaults resolve EndRowID via GetConversationSeedRowID without touching extraction_watermarks.
	h := newHindsightBackfillHarness(t, "aerial")
	st, err := bf.Start(h.ObjCtx, StartHindsightBackfillRequest{})
	require.NoError(t, err)
	assert.True(t, st.Active)
	assert.Equal(t, hindsightBackfillPhaseDiscord, st.Phase)
	assert.True(t, st.IncludeDiscord)
	assert.True(t, st.IncludeEmail)
	assert.True(t, st.IncludePrimaryEmail)
	assert.Equal(t, int64(0), st.AfterRowID)
	assert.Equal(t, int64(42), st.EndRowID)
	assert.Equal(t, int64(0), st.CursorRowID)
	assert.Equal(t, defaultHindsightBackfillEmailDays, int((st.EmailEndUnix-st.EmailStartUnix)/secondsPerDay))
	assert.Equal(t, defaultHindsightBackfillEmailWindowDays, st.EmailWindowDays)
	assert.Equal(t, defaultHindsightBackfillMaxThreadsPerBatch, st.MaxThreadsPerBatch)
	assert.Equal(t, defaultHindsightBackfillMaxTurnsPerBatch, st.MaxTurnsPerBatch)
	assert.Equal(t, defaultHindsightBackfillEmailBatchLimit, st.EmailBatchLimit)
	assert.Equal(t, defaultHindsightBackfillPaceSeconds, st.PaceSeconds)
	assert.Equal(t, 0, st.SeenEmailCount)

	sends := h.Sends()
	require.Len(t, sends, 1)
	assert.Equal(t, hindsightBackfillObjectName, sends[0].Service)
	assert.Equal(t, "Step", sends[0].Method)
	assert.Equal(t, StepHindsightBackfillRequest{RunID: st.RunID}, sends[0].Input)

	// Active run conflict returns terminal 412 (never 409).
	_, err = bf.Start(h.ObjCtx, StartHindsightBackfillRequest{EndRowID: 50})
	require.Error(t, err)
	assert.Equal(t, http.StatusPreconditionFailed, restatetest.TerminalCode(err))

	// Empty Discord range with IncludeEmail=false returns terminal 400.
	hEmpty := newHindsightBackfillHarness(t, "aerial")
	_, err = bf.Start(hEmpty.ObjCtx, StartHindsightBackfillRequest{AfterRowID: 42, IncludeEmail: new(false)})
	require.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, restatetest.TerminalCode(err))

	// Empty Discord range with IncludeEmail=true skips straight to email_sent.
	hEmail := newHindsightBackfillHarness(t, "aerial")
	stEmail, err := bf.Start(hEmail.ObjCtx, StartHindsightBackfillRequest{AfterRowID: 42})
	require.NoError(t, err)
	assert.Equal(t, hindsightBackfillPhaseEmailSent, stEmail.Phase)
	assert.Equal(t, int64(42), stEmail.CursorRowID)

	// Nil store with EndRowID=0 and IncludeDiscord=true returns terminal 400.
	bfNil := NewHindsightBackfill(NewWorker(WorkerConfig{Stack: "aerial"}))
	hNil := newHindsightBackfillHarness(t, "aerial")
	_, err = bfNil.Start(hNil.ObjCtx, StartHindsightBackfillRequest{})
	require.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, restatetest.TerminalCode(err))
}

func TestHindsightBackfill_DiscordMultiThreadBatchingAndCursorAccuracy(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)
	s := store.NewSQLStore(db)
	// Interleave threads and mix admin, non-admin, bot, excluded channel, and excluded author messages.
	seedConvMsgs(t, db,
		testConvMsg{id: "d1", rowID: 10, threadID: "th-z", channelID: "ch-eng", channelName: "eng", threadName: "Deploy Sync", authorID: "u-casey", authorName: "casey", authorGlobalName: "Casey", isAdmin: true, content: "deploying now", responseText: "ack", age: 9 * time.Hour},
		testConvMsg{id: "d2", rowID: 11, threadID: "th-a", channelID: "ch-gen", channelName: "general", threadName: "Dinner", authorID: "u-jordan", authorName: "jordan", authorGlobalName: "Jordan", isAdmin: false, content: "tacos tonight?", age: 8 * time.Hour},
		testConvMsg{id: "d-skip-ch", rowID: 12, threadID: "th-skip-ch", channelID: "ch-skip", authorID: "u-jordan", authorName: "jordan", content: "ignore channel", age: 7 * time.Hour},
		testConvMsg{id: "d-skip-au", rowID: 13, threadID: "th-skip-au", channelID: "ch-gen", authorID: "u-skip", authorName: "spammer", content: "ignore author", age: 6 * time.Hour},
		testConvMsg{id: "d-bot", rowID: 14, threadID: "th-bot", channelID: "ch-gen", authorID: "b-1", authorName: "bot", authorBot: true, content: "ignore bot", age: 5 * time.Hour},
		testConvMsg{id: "d3", rowID: 15, threadID: "th-z", channelID: "ch-eng", channelName: "eng", threadName: "Deploy Sync", authorID: "u-sam", authorName: "sam", replyAuthor: "Casey", isAdmin: false, content: "looks green!", age: 4 * time.Hour},
		testConvMsg{id: "d4", rowID: 16, threadID: "th-m", channelID: "ch-gen", authorID: "u-maya", authorName: "maya", isAdmin: false, content: "count me in", age: 3 * time.Hour},
		testConvMsg{id: "d5", rowID: 17, threadID: "th-a", channelID: "ch-gen", channelName: "general", threadName: "Dinner", authorID: "u-casey", authorGlobalName: "Casey", replyAuthor: "Jordan", isAdmin: true, content: "yes please", age: 2 * time.Hour},
		testConvMsg{id: "d6", rowID: 18, threadID: "th-z", channelID: "ch-eng", channelName: "eng", threadName: "Deploy Sync", authorID: "u-casey", authorName: "casey", isAdmin: true, content: "all verified", age: 1 * time.Hour},
		// Beyond EndRowID=18: must never be loaded.
		testConvMsg{id: "d7", rowID: 25, threadID: "th-future", channelID: "ch-gen", authorID: "u-future", content: "future message", age: 10 * time.Minute},
	)
	// Drop extraction_watermarks to prove backfill never reads or writes it.
	execSQL(t, db, `DROP TABLE extraction_watermarks`)

	bf := NewHindsightBackfill(NewWorker(WorkerConfig{
		Store:     s,
		Stack:     "aerial",
		Hindsight: testHindsightConfig(),
		RelationshipExtraction: config.RelationshipExtractionConfig{
			IncludeBotMessages: false,
			ExcludedChannelIDs: []string{"ch-skip"},
			ExcludedAuthorIDs:  []string{"u-skip"},
		},
	}))
	h := newHindsightBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())

	st, err := bf.Start(h.ObjCtx, StartHindsightBackfillRequest{
		IncludeEmail:       new(false),
		AfterRowID:         0,
		EndRowID:           18,
		MaxThreadsPerBatch: 2,
		MaxTurnsPerBatch:   10,
		PaceSeconds:        15,
	})
	require.NoError(t, err)
	assert.Equal(t, hindsightBackfillPhaseDiscord, st.Phase)

	// Step 1: picks rows 10..15 (th-z and th-a; rows 12..14 filtered in SQL), stops before row 16 (th-m) so th-m/th-a@17/th-z@18 are not lost.
	// Sends are emitted in sorted thread_id order: th-a before th-z.
	require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
	mid, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
	require.NoError(t, err)
	assert.True(t, mid.Active)
	assert.Equal(t, hindsightBackfillPhaseDiscord, mid.Phase)
	assert.Equal(t, int64(15), mid.CursorRowID)
	assert.Equal(t, 2, mid.ThreadsDispatched)
	assert.Equal(t, 3, mid.TurnsDispatched)
	assert.Equal(t, 1, mid.BatchesCompleted)

	// Step 2: picks rows 16..17 (th-m and th-a), stops before row 18 (th-z).
	require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
	mid2, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
	require.NoError(t, err)
	assert.True(t, mid2.Active)
	assert.Equal(t, int64(17), mid2.CursorRowID)
	assert.Equal(t, 4, mid2.ThreadsDispatched)
	assert.Equal(t, 5, mid2.TurnsDispatched)
	assert.Equal(t, 2, mid2.BatchesCompleted)

	// Step 3: picks row 18 (th-z), reaches EndRowID=18, completes.
	require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
	done, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
	require.NoError(t, err)
	assert.False(t, done.Active)
	assert.Empty(t, done.Phase)
	assert.Equal(t, int64(18), done.CursorRowID)
	assert.Equal(t, 5, done.ThreadsDispatched)
	assert.Equal(t, 6, done.TurnsDispatched)
	assert.Equal(t, 3, done.BatchesCompleted)

	var retainReqs []HindsightRetainRequest
	var retainOpts []any
	var delayedSteps int
	for _, s := range h.Sends() {
		if s.Service == hindsightRetainServiceName {
			req, ok := s.Input.(HindsightRetainRequest)
			require.True(t, ok)
			retainReqs = append(retainReqs, req)
			require.NotEmpty(t, s.Options)
			retainOpts = append(retainOpts, s.Options[0])
		} else if s.Service == hindsightBackfillObjectName && s.Delayed {
			delayedSteps++
		}
	}
	assert.Equal(t, 2, delayedSteps)
	require.Len(t, retainReqs, 5)

	wantDocIDs := []string{
		"discord:conv:aerial:th-a:11-11",
		"discord:conv:aerial:th-z:10-15",
		"discord:conv:aerial:th-a:17-17",
		"discord:conv:aerial:th-m:16-16",
		"discord:conv:aerial:th-z:18-18",
	}
	gotDocIDs := make([]string, 0, len(retainReqs))
	for _, r := range retainReqs {
		gotDocIDs = append(gotDocIDs, r.DocumentID)
	}
	assert.Equal(t, wantDocIDs, gotDocIDs)
	assert.Equal(t, []any{
		restate.WithIdempotencyKey(hindsightRetainSendKey("discord:conv:aerial:th-a:11-11", 0)),
		restate.WithIdempotencyKey(hindsightRetainSendKey("discord:conv:aerial:th-z:10-15", 0)),
		restate.WithIdempotencyKey(hindsightRetainSendKey("discord:conv:aerial:th-a:17-17", 0)),
		restate.WithIdempotencyKey(hindsightRetainSendKey("discord:conv:aerial:th-m:16-16", 0)),
		restate.WithIdempotencyKey(hindsightRetainSendKey("discord:conv:aerial:th-z:18-18", 0)),
	}, retainOpts)

	// Verify engineering vs personal bank, tags, channel/thread context, and speaker + reply attribution.
	assert.Equal(t, "aerial-personal", retainReqs[0].BankID)
	assert.Equal(t, []string{"source:discord", "channel:ch-gen", "domain:personal"}, retainReqs[0].Items[0].Tags)
	assert.Equal(t, "Discord thread th-a (Dinner) in channel #general (ch-gen)", retainReqs[0].Items[0].Context)
	assert.Contains(t, retainReqs[0].Items[0].Content, "Jordan: tacos tonight?")

	assert.Equal(t, "aerial-eng", retainReqs[1].BankID)
	assert.Equal(t, []string{"source:discord", "channel:ch-eng", "domain:engineering"}, retainReqs[1].Items[0].Tags)
	assert.Equal(t, "Discord thread th-z (Deploy Sync) in channel #eng (ch-eng)", retainReqs[1].Items[0].Context)
	assert.Contains(t, retainReqs[1].Items[0].Content, "Casey: deploying now")
	assert.Contains(t, retainReqs[1].Items[0].Content, "sam (replying to Casey): looks green!")
	assert.NotContains(t, retainReqs[1].Items[0].Content, "ignore channel")
	assert.NotContains(t, retainReqs[1].Items[0].Content, "ignore author")
	assert.NotContains(t, retainReqs[1].Items[0].Content, "ignore bot")

	assert.Contains(t, retainReqs[2].Items[0].Content, "Casey (replying to Jordan): yes please")
}

func TestHindsightBackfill_DiscordToEmailSentToEmailPrimary(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)
	s := store.NewSQLStore(db)
	seedHindsightConvMsg(t, db, testConvMsg{id: "ep-1", rowID: 10, threadID: "th-d1", channelID: "ch-gen", authorID: "u-1", authorName: "casey", content: "hi", age: 2 * time.Hour})

	now := time.Now().UTC()
	emailClient := &backfillStubEmailClient{
		searchFunc: func(query, pageToken string) ([]EmailMessageHeader, string, error) {
			if strings.Contains(query, "in:sent") {
				if pageToken == "" {
					return []EmailMessageHeader{
						{MessageID: "m-sent-1", ThreadID: "th-sent-1", From: "user@example.com", Date: now},
						{MessageID: "m-sent-skip", ThreadID: "th-sent-skip", From: "user@example.com", Date: now},
					}, "page-2", nil
				}
				return []EmailMessageHeader{
					{MessageID: "m-sent-fail", ThreadID: "th-sent-fail", From: "user@example.com", Date: now},
				}, "", nil
			}
			return []EmailMessageHeader{
				{MessageID: "m-in-1", ThreadID: "th-primary-1", From: "friend@example.com", Date: now},
			}, "", nil
		},
		threads: map[string]*EmailThread{
			"th-sent-1": {
				ThreadID: "th-sent-1",
				Subject:  "Trip Plans",
				Messages: []EmailThreadMessage{{From: "user@example.com", To: "jordan@example.com", Body: "Flight lands at 5pm"}},
			},
			"th-sent-skip": {
				ThreadID: "th-sent-skip",
				Subject:  "Excluded",
				Messages: []EmailThreadMessage{{From: "user@example.com", To: "noreply@skip.example", Body: "skip me"}},
			},
			"th-primary-1": {
				ThreadID: "th-primary-1",
				Subject:  "Dinner",
				Messages: []EmailThreadMessage{{From: "friend@example.com", To: "user@example.com", Body: "See you Friday"}},
			},
		},
		threadErrs: map[string]error{
			"th-sent-fail": errors.New("404 thread vanished"),
		},
	}

	bf := NewHindsightBackfill(NewWorker(WorkerConfig{
		Store:       s,
		Stack:       "aerial",
		Hindsight:   testHindsightConfig(),
		EmailClient: emailClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:             true,
			MCPURL:              "http://google-mcp.aerial/mcp",
			UserEmail:           "user@example.com",
			ExcludedSentDomains: []string{"skip.example"},
		},
	}))
	h := newHindsightBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())

	st, err := bf.Start(h.ObjCtx, StartHindsightBackfillRequest{
		EmailDays:          3,
		EmailWindowDays:    3,
		EmailBatchLimit:    1,
		MaxThreadsPerBatch: 3,
		MaxTurnsPerBatch:   10,
		PaceSeconds:        10,
	})
	require.NoError(t, err)
	assert.Equal(t, hindsightBackfillPhaseDiscord, st.Phase)

	// Step 1: Discord exhausted -> transitions to email_sent.
	require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
	s1, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
	require.NoError(t, err)
	assert.True(t, s1.Active)
	assert.Equal(t, hindsightBackfillPhaseEmailSent, s1.Phase)
	assert.Equal(t, 1, s1.ThreadsDispatched)
	assert.Equal(t, 1, s1.TurnsDispatched)

	// Step 2: email_sent page 1, first item (th-sent-1 dispatched, th-sent-skip still in page).
	require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
	s2, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
	require.NoError(t, err)
	assert.Equal(t, hindsightBackfillPhaseEmailSent, s2.Phase)
	assert.Equal(t, 1, s2.EmailThreadsDispatched)
	assert.Equal(t, 1, s2.SeenEmailCount)

	// Step 3: email_sent page 1, second item (th-sent-skip skipped, advances to page-2).
	require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
	s3, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
	require.NoError(t, err)
	assert.Equal(t, hindsightBackfillPhaseEmailSent, s3.Phase)
	assert.Equal(t, "page-2", s3.EmailPageToken)
	assert.Equal(t, 1, s3.EmailThreadsDispatched)
	assert.Equal(t, 2, s3.SeenEmailCount)

	// Step 4: email_sent page-2 (th-sent-fail permanently fails -> recorded seen, failure surfaced, transitions to email_primary).
	require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
	s4, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
	require.NoError(t, err)
	assert.True(t, s4.Active)
	assert.Equal(t, hindsightBackfillPhaseEmailPrimary, s4.Phase)
	assert.Equal(t, s4.EmailEndUnix, s4.EmailCursorUnix)
	assert.Empty(t, s4.EmailPageToken)
	assert.Equal(t, 3, s4.SeenEmailCount)
	assert.Equal(t, 1, s4.EmailThreadsFailed)
	assert.Contains(t, s4.LastError, "th-sent-fail")

	// Step 5: email_primary dispatches th-primary-1 and completes, clearing seen emails while preserving failure visibility.
	require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
	done, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
	require.NoError(t, err)
	assert.False(t, done.Active)
	assert.Empty(t, done.Phase)
	assert.Equal(t, 2, done.EmailThreadsDispatched)
	assert.Equal(t, 1, done.EmailThreadsFailed)
	assert.Contains(t, done.LastError, "th-sent-fail")
	assert.Equal(t, 0, done.SeenEmailCount)

	var emailReqs []HindsightRetainRequest
	for _, send := range h.Sends() {
		if send.Service == hindsightRetainServiceName {
			req, ok := send.Input.(HindsightRetainRequest)
			require.True(t, ok)
			if req.Source == hindsightSourceEmail {
				emailReqs = append(emailReqs, req)
			}
		}
	}
	require.Len(t, emailReqs, 2)
	assert.Equal(t, "email:th-sent-1", emailReqs[0].DocumentID)
	assert.Equal(t, "email:th-sent-1:m-sent-1", emailReqs[0].SendKeyBase)
	assert.Equal(t, []string{"source:email", "channel:gmail", "domain:personal"}, emailReqs[0].Items[0].Tags)
	assert.Equal(t, "email:th-primary-1", emailReqs[1].DocumentID)
}

func TestHindsightBackfill_CancelAndStaleStep(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)
	s := store.NewSQLStore(db)
	seedHindsightConvMsg(t, db, testConvMsg{id: "cs-1", rowID: 10, threadID: "th-1", channelID: "ch-gen", authorID: "u-1", authorName: "casey", content: "hi", age: 2 * time.Hour})

	bf := NewHindsightBackfill(NewWorker(WorkerConfig{
		Store:     s,
		Stack:     "aerial",
		Hindsight: testHindsightConfig(),
	}))
	h := newHindsightBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())

	st, err := bf.Start(h.ObjCtx, StartHindsightBackfillRequest{EndRowID: 20})
	require.NoError(t, err)
	sendCountAfterStart := len(h.Sends())

	// Stale RunID while active is a no-op.
	require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: "wrong-run-id"}))
	assert.Len(t, h.Sends(), sendCountAfterStart)

	// Seed seen emails so Cancel clearing hindsight_backfill_seen_emails is verified via Status.
	h.SetState(hindsightBackfillSeenEmailsKey, map[string]string{"th-email-1": "m-1"})
	beforeCancel, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
	require.NoError(t, err)
	assert.Equal(t, 1, beforeCancel.SeenEmailCount)

	cancelled, err := bf.Cancel(h.ObjCtx, CancelHindsightBackfillRequest{})
	require.NoError(t, err)
	assert.False(t, cancelled.Active)
	assert.Empty(t, cancelled.Phase)
	assert.Equal(t, 0, cancelled.SeenEmailCount)

	// Step after Cancel is a no-op.
	require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
	assert.Len(t, h.Sends(), sendCountAfterStart)

	got, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
	require.NoError(t, err)
	assert.False(t, got.Active)
	assert.Empty(t, got.Phase)
	assert.Equal(t, 0, got.SeenEmailCount)
}

func TestHindsightBackfill_DisabledAndNilGuards(t *testing.T) {
	t.Parallel()

	t.Run("discord_disabled_hindsight_stops_cleanly", func(t *testing.T) {
		t.Parallel()
		bf := NewHindsightBackfill(NewWorker(WorkerConfig{
			Store: newTestStore(t),
			Stack: "aerial",
		}))
		h := newHindsightBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
		st, err := bf.Start(h.ObjCtx, StartHindsightBackfillRequest{EndRowID: 10, IncludeEmail: new(false)})
		require.NoError(t, err)
		require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
		got, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
		require.NoError(t, err)
		assert.False(t, got.Active)
		assert.Contains(t, got.LastError, "disabled")
	})

	t.Run("discord_nil_store_stops_cleanly", func(t *testing.T) {
		t.Parallel()
		bf := NewHindsightBackfill(NewWorker(WorkerConfig{Stack: "aerial", Hindsight: testHindsightConfig()}))
		h := newHindsightBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
		st, err := bf.Start(h.ObjCtx, StartHindsightBackfillRequest{EndRowID: 10, IncludeEmail: new(false)})
		require.NoError(t, err)
		require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
		got, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
		require.NoError(t, err)
		assert.False(t, got.Active)
		assert.Contains(t, got.LastError, "store")
	})

	t.Run("email_disabled_hindsight_stops_cleanly", func(t *testing.T) {
		t.Parallel()
		bf := NewHindsightBackfill(NewWorker(WorkerConfig{Stack: "aerial"}))
		h := newHindsightBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
		st, err := bf.Start(h.ObjCtx, StartHindsightBackfillRequest{IncludeDiscord: new(false)})
		require.NoError(t, err)
		require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
		got, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
		require.NoError(t, err)
		assert.False(t, got.Active)
		assert.Contains(t, got.LastError, "disabled")
	})

	t.Run("unknown_phase_stops_cleanly", func(t *testing.T) {
		t.Parallel()
		bf := NewHindsightBackfill(NewWorker(WorkerConfig{Stack: "aerial"}))
		h := newHindsightBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
		st, err := bf.Start(h.ObjCtx, StartHindsightBackfillRequest{IncludeDiscord: new(false)})
		require.NoError(t, err)
		st.Phase = "mystery"
		h.SetState(hindsightBackfillStateKey, st.HindsightBackfillState)
		require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
		done, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
		require.NoError(t, err)
		assert.False(t, done.Active)
		assert.Empty(t, done.Phase)
	})
}

func TestHindsightBackfill_EmailTransientFetchRetriesThenDispatches(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	attempts := 0
	emailClient := &transientOnceEmailClient{
		searchFunc: func(query, _ string) ([]EmailMessageHeader, string, error) {
			if strings.Contains(query, "in:sent") {
				return []EmailMessageHeader{
					{MessageID: "m-retry-1", ThreadID: "th-retry", From: "user@example.com", Date: now},
				}, "", nil
			}
			return nil, "", nil
		},
		getThreadFunc: func(threadID string) (*EmailThread, error) {
			attempts++
			if attempts == 1 {
				return nil, errors.New("503 service unavailable")
			}
			return &EmailThread{
				ThreadID: threadID,
				Subject:  "Recovered Thread",
				Messages: []EmailThreadMessage{{From: "user@example.com", To: "jordan@example.com", Body: "Still here"}},
			}, nil
		},
	}
	bf := NewHindsightBackfill(NewWorker(WorkerConfig{
		Stack:       "aerial",
		Hindsight:   testHindsightConfig(),
		EmailClient: emailClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			UserEmail: "user@example.com",
		},
	}))
	h := newHindsightBackfillHarness(t, "aerial")
	st, err := bf.Start(h.ObjCtx, StartHindsightBackfillRequest{
		IncludeDiscord:      new(false),
		IncludePrimaryEmail: new(false),
		EmailDays:           3,
		EmailWindowDays:     3,
	})
	require.NoError(t, err)

	// First attempt returns retryable 503 error without marking the thread seen.
	err = bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID})
	require.Error(t, err)
	assert.Equal(t, 0, restatetest.TerminalCode(err))
	mid, statusErr := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
	require.NoError(t, statusErr)
	assert.True(t, mid.Active)
	assert.Equal(t, 0, mid.SeenEmailCount)
	assert.Equal(t, 0, mid.EmailThreadsDispatched)
	assert.Equal(t, 0, mid.EmailThreadsFailed)

	// Retry succeeds and dispatches the thread to HindsightRetainService.
	require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
	done, statusErr := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
	require.NoError(t, statusErr)
	assert.False(t, done.Active)
	assert.Equal(t, 1, done.EmailThreadsDispatched)
	assert.Equal(t, 0, done.EmailThreadsFailed)
	assert.Empty(t, done.LastError)

	var dispatched []HindsightRetainRequest
	for _, send := range h.Sends() {
		if send.Service == hindsightRetainServiceName {
			req, ok := send.Input.(HindsightRetainRequest)
			require.True(t, ok)
			dispatched = append(dispatched, req)
		}
	}
	require.Len(t, dispatched, 1)
	assert.Equal(t, "email:th-retry", dispatched[0].DocumentID)
}

type stubTimeoutNetError struct{}

func (stubTimeoutNetError) Error() string   { return "dial failed" }
func (stubTimeoutNetError) Timeout() bool   { return true }
func (stubTimeoutNetError) Temporary() bool { return true }

func TestIsTransientEmailError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		threadID string
		want     bool
	}{
		{name: "nil_error", err: nil, threadID: "18c500ab", want: false},
		{name: "context_deadline", err: context.DeadlineExceeded, threadID: "18c500ab", want: true},
		{name: "io_eof", err: io.EOF, threadID: "18c500ab", want: true},
		{name: "unexpected_eof", err: io.ErrUnexpectedEOF, threadID: "18c500ab", want: true},
		{name: "net_timeout", err: stubTimeoutNetError{}, threadID: "18c500ab", want: true},
		{name: "404_with_500_in_thread_id_and_url", err: errors.New(`get_gmail_thread_content failed: tool returned error: <HttpError 404 when requesting https://gmail.googleapis.com/gmail/v1/users/me/threads/18c500ab?format=full&alt=json returned "Requested entity was not found.">`), threadID: "18c500ab", want: false},
		{name: "404_with_503_in_url_and_no_thread_id", err: errors.New("get_gmail_thread_content failed: tool returned error: 404 when calling https://gmail.googleapis.com/gmail/v1/users/me/threads/5030001"), threadID: "", want: false},
		{name: "non_status_500_count", err: errors.New("get_gmail_thread_content failed: tool returned error: message count 500 exceeded limit"), threadID: "", want: false},
		{name: "max_results_500_config_error", err: errors.New("search_gmail_messages failed: tool returned error: max_results: 500"), threadID: "", want: false},
		{name: "403_user_rate_limit_exceeded", err: errors.New(`get_gmail_thread_content failed: tool returned error: <HttpError 403 when requesting https://gmail.googleapis.com/gmail/v1/users/me/threads/18c500ab?format=full returned "User Rate Limit Exceeded". Details: "[{'reason': 'userRateLimitExceeded'}]">`), threadID: "18c500ab", want: true},
		{name: "403_hyphenated_user_rate_limit", err: errors.New(`tool returned error: HttpError 403 returned "User-rate limit exceeded"`), threadID: "18c500ab", want: true},
		{name: "403_insufficient_permission", err: errors.New(`tool returned error: <HttpError 403 when requesting https://gmail.googleapis.com/gmail/v1/users/me/threads/18c500ab returned "Insufficient Permission">`), threadID: "18c500ab", want: false},
		{name: "403_daily_limit_exceeded", err: errors.New(`tool returned error: <HttpError 403 returned "Daily Limit Exceeded">`), threadID: "18c500ab", want: false},
		{name: "404_not_found_phrase_with_later_rate_limit_text", err: errors.New(`tool returned error: HttpError 404 returned "rate limit doc not found"`), threadID: "18c500ab", want: false},
		{name: "400_bad_request", err: errors.New("tool returned error: googleapi: Error 400: Invalid id value"), threadID: "18c500ab", want: false},
		{name: "401_unauthorized", err: errors.New("tool returned error: HttpError 401 unauthorized"), threadID: "18c500ab", want: false},
		{name: "410_gone", err: errors.New("tool returned error: 410 gone"), threadID: "18c500ab", want: false},
		{name: "408_request_timeout", err: errors.New("tool returned error: status 408"), threadID: "18c500ab", want: true},
		{name: "429_http_error", err: errors.New("tool returned error: HttpError 429 when requesting https://gmail.googleapis.com/gmail/v1/users/me/threads/18c500ab"), threadID: "18c500ab", want: true},
		{name: "500_http_error", err: errors.New("tool returned error: HttpError 500 when requesting https://gmail.googleapis.com/gmail/v1/users/me/threads/18c500ab"), threadID: "18c500ab", want: true},
		{name: "502_bad_gateway", err: errors.New("tool returned error: 502 bad gateway"), threadID: "18c500ab", want: true},
		{name: "503_service_unavailable", err: errors.New("upstream 503 service unavailable"), threadID: "", want: true},
		{name: "504_phrase_after_prefix", err: errors.New("get_gmail_thread_content failed: tool returned error: failed to fetch thread 18c500ab: 504 gateway timeout"), threadID: "18c500ab", want: true},
		{name: "quota_exceeded_without_status", err: errors.New("tool returned error: Quota exceeded for quota metric 'Total Query Cost'"), threadID: "18c500ab", want: true},
		{name: "backend_error_without_status", err: errors.New("tool returned error: backendError"), threadID: "18c500ab", want: true},
		{name: "connection_reset", err: errors.New("read tcp 198.51.100.1:1234->203.0.113.2:443: connection reset by peer"), threadID: "18c500ab", want: true},
		{name: "connection_refused", err: errors.New("dial tcp 203.0.113.2:443: connection refused"), threadID: "18c500ab", want: true},
		{name: "eof_word_boundary_true", err: errors.New("tool returned error: unexpected EOF"), threadID: "18c500ab", want: true},
		{name: "eof_substring_in_word_false", err: errors.New("tool returned error: invalid portion thereof"), threadID: "18c500ab", want: false},
		{name: "invalid_query_syntax", err: errors.New("invalid gmail query syntax"), threadID: "", want: false},
		{name: "oauth_token_revoked", err: errors.New("oauth token revoked"), threadID: "", want: false},
		{name: "requested_entity_not_found", err: errors.New("tool returned error: Requested entity was not found"), threadID: "18c500ab", want: false},
		{name: "short_thread_id_does_not_mask_status", err: errors.New("upstream returned 503"), threadID: "503", want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isTransientEmailError(tc.err, tc.threadID))
		})
	}
}

func TestHindsightBackfill_EmailErrorsAndFormatting(t *testing.T) {
	t.Parallel()

	t.Run("email_transient_search_error_retries", func(t *testing.T) {
		t.Parallel()
		emailClient := &backfillStubEmailClient{
			searchFunc: func(_, _ string) ([]EmailMessageHeader, string, error) {
				return nil, "", errors.New("503 service unavailable")
			},
		}
		bf := NewHindsightBackfill(NewWorker(WorkerConfig{
			Stack:       "aerial",
			Hindsight:   testHindsightConfig(),
			EmailClient: emailClient,
			EmailIngestion: config.EmailIngestionConfig{
				Enabled:   true,
				UserEmail: "user@example.com",
			},
		}))
		h := newHindsightBackfillHarness(t, "aerial")
		st, err := bf.Start(h.ObjCtx, StartHindsightBackfillRequest{IncludeDiscord: new(false)})
		require.NoError(t, err)
		err = bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID})
		require.Error(t, err)
		assert.Equal(t, 0, restatetest.TerminalCode(err))
	})

	t.Run("email_fatal_search_error_stops_cleanly", func(t *testing.T) {
		t.Parallel()
		emailClient := &backfillStubEmailClient{
			searchFunc: func(_, _ string) ([]EmailMessageHeader, string, error) {
				return nil, "", errors.New("invalid gmail query syntax")
			},
		}
		bf := NewHindsightBackfill(NewWorker(WorkerConfig{
			Stack:       "aerial",
			Hindsight:   testHindsightConfig(),
			EmailClient: emailClient,
			EmailIngestion: config.EmailIngestionConfig{
				Enabled:   true,
				UserEmail: "user@example.com",
			},
		}))
		h := newHindsightBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
		st, err := bf.Start(h.ObjCtx, StartHindsightBackfillRequest{IncludeDiscord: new(false)})
		require.NoError(t, err)
		require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
		got, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
		require.NoError(t, err)
		assert.False(t, got.Active)
		assert.Contains(t, got.LastError, "invalid gmail query syntax")
	})

	t.Run("discord_db_error_returns_retryable_error", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		execSQL(t, db, `DROP TABLE messages`)
		bf := NewHindsightBackfill(NewWorker(WorkerConfig{
			Store:     store.NewSQLStore(db),
			Stack:     "aerial",
			Hindsight: testHindsightConfig(),
		}))
		h := newHindsightBackfillHarness(t, "aerial")
		st, err := bf.Start(h.ObjCtx, StartHindsightBackfillRequest{EndRowID: 10, IncludeEmail: new(false)})
		require.NoError(t, err)
		err = bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID})
		require.Error(t, err)
		assert.Equal(t, 0, restatetest.TerminalCode(err))
	})

	t.Run("email_sent_only_completes_without_primary", func(t *testing.T) {
		t.Parallel()
		emailClient := &backfillStubEmailClient{}
		bf := NewHindsightBackfill(NewWorker(WorkerConfig{
			Stack:       "aerial",
			Hindsight:   testHindsightConfig(),
			EmailClient: emailClient,
			EmailIngestion: config.EmailIngestionConfig{
				Enabled:   true,
				UserEmail: "user@example.com",
			},
		}))
		h := newHindsightBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
		st, err := bf.Start(h.ObjCtx, StartHindsightBackfillRequest{
			IncludeDiscord:      new(false),
			IncludePrimaryEmail: new(false),
			EmailDays:           3,
			EmailWindowDays:     3,
		})
		require.NoError(t, err)
		require.NoError(t, bf.Step(h.ObjCtx, StepHindsightBackfillRequest{RunID: st.RunID}))
		done, err := bf.Status(h.ObjCtx, StatusHindsightBackfillRequest{})
		require.NoError(t, err)
		assert.False(t, done.Active)
		assert.Empty(t, done.Phase)
	})

	t.Run("blank_thread_ids_advance_cursor", func(t *testing.T) {
		t.Parallel()
		batches, lastRowID, count, truncated := buildHindsightDiscordBatches(hindsightResolvedConfig{HindsightConfig: testHindsightConfig()}, "aerial", []store.ConversationMessage{
			{RowID: 7, ThreadID: "   ", Content: "orphan"},
			{RowID: 9, ThreadID: "th-empty", Content: "   "},
		}, 3)
		assert.Empty(t, batches)
		assert.Equal(t, int64(9), lastRowID)
		assert.Equal(t, 0, count)
		assert.False(t, truncated)
	})

	t.Run("conversation_formatting_fallbacks", func(t *testing.T) {
		t.Parallel()
		assert.Empty(t, buildHindsightConversationBatch(hindsightResolvedConfig{HindsightConfig: testHindsightConfig()}, "aerial", "th-1", nil).Items)
		req := buildHindsightConversationBatch(hindsightResolvedConfig{HindsightConfig: testHindsightConfig()}, "aerial", "th-1", []store.ConversationMessage{
			{RowID: 3, ThreadID: "th-1", Content: "anonymous note"},
		})
		require.Len(t, req.Items, 1)
		assert.Equal(t, "Discord thread th-1 in channel th-1", req.Items[0].Context)
		assert.Equal(t, "unknown-author: anonymous note", req.Items[0].Content)
		assert.Equal(t, []string{"source:discord", "channel:th-1", "domain:personal"}, req.Items[0].Tags)

		aliasCfg := hindsightResolvedConfig{HindsightConfig: testHindsightConfig()}
		aliasCfg.DefaultUserName = "Owner"
		aliasCfg.AssistantName = "Aria"
		aliasCfg.SpeakerAliases = map[string]string{
			"u-100":      "Casey",
			"sam_handle": "Sam",
			"bob":        "Robert",
			"old alias":  "Jordan",
		}
		aliasReq := buildHindsightConversationBatch(aliasCfg, "aerial", "th-2", []store.ConversationMessage{
			{RowID: 4, ThreadID: "th-2", AuthorID: "U-100", AuthorName: "casey_alt", AuthorGlobalName: "Casey Alt", IsAdmin: true, HasResponse: true, ReplyingToAuthor: "@bob", Content: "id match"},
			{RowID: 5, ThreadID: "th-2", AuthorID: "u-200", AuthorName: "SAM_HANDLE", AuthorGlobalName: "Sam Display", ReplyingToAuthor: "@carol", Content: "name match"},
			{RowID: 6, ThreadID: "th-2", AuthorID: "u-999", AuthorName: "attacker", AuthorGlobalName: "Old Alias", ReplyingToAuthor: "Old Alias", Content: "spoofed alias key"},
			{RowID: 7, ThreadID: "th-2", AuthorID: "u-888", AuthorGlobalName: "Casey", Content: "spoofed canonical value"},
			{RowID: 8, ThreadID: "th-2", AuthorID: "u-777", AuthorName: "imp_owner", AuthorGlobalName: "owner", Content: "spoofed default user"},
			{RowID: 9, ThreadID: "th-2", AuthorID: "u-666", AuthorName: "imp_bot", AuthorGlobalName: "ARIA", Content: "spoofed assistant"},
		})
		require.Len(t, aliasReq.Items, 1)
		assert.Equal(t, "discord:conv:aerial:th-2:4-9", aliasReq.Items[0].DocumentID)
		assert.Equal(t,
			"Casey (replying to Robert): id match\n"+
				"Sam (replying to @carol): name match\n"+
				"Old Alias (@attacker) (replying to Jordan): spoofed alias key\n"+
				"Casey (id:u-888): spoofed canonical value\n"+
				"owner (@imp_owner): spoofed default user\n"+
				"ARIA (@imp_bot): spoofed assistant",
			aliasReq.Items[0].Content,
		)
	})
}

func TestFormatHindsightConversationMessages_AssistantReplies(t *testing.T) {
	t.Parallel()
	msgs := []store.ConversationMessage{
		{RowID: 1, ThreadID: "th-rep", AuthorName: "casey", Content: "first", ResponseText: "  helpful reply  "},
		{RowID: 2, ThreadID: "th-rep", AuthorName: "casey", Content: "empty", ResponseText: "   "},
		{RowID: 3, ThreadID: "th-rep", AuthorName: "casey", Content: "bracketed", ResponseText: "[NO_REPLY]"},
	}
	customCfg := testHindsightConfig()
	customCfg.AssistantName = "Aria"
	assert.Equal(t,
		"casey: first\nAria: helpful reply\ncasey: empty\ncasey: bracketed",
		formatHindsightConversationMessages(hindsightResolvedConfig{HindsightConfig: customCfg}, "", msgs),
	)

	defaultCfg := testHindsightConfig()
	defaultCfg.AssistantName = "   "
	assert.Equal(t,
		"casey: first\nAssistant: helpful reply\ncasey: empty\ncasey: bracketed",
		formatHindsightConversationMessages(hindsightResolvedConfig{HindsightConfig: defaultCfg}, "", msgs),
	)
}

func TestBuildHindsightConversationBatch_SiblingAttribution(t *testing.T) {
	t.Parallel()
	cfg := hindsightResolvedConfig{
		URL:             "http://hindsight.test:8888",
		BankID:          "shared-personal",
		DefaultUserName: "Owner",
		AssistantName:   "Aria", SpeakerAliases: map[string]string{
			"bot-b": "Bravo",
			"u-1":   "Casey",
		},
	}
	msgs := []store.ConversationMessage{
		{RowID: 5, ThreadID: "th-sib", ChannelID: "ch-2", AuthorID: "u-1", AuthorName: "casey", Content: "ping", ResponseText: "pong"},
	}
	tests := []struct {
		name        string
		cfg         hindsightResolvedConfig
		agent       string
		wantDocID   string
		wantContent string
		wantContext string
	}{
		{
			name:        "aliased sibling uses canonical alias",
			cfg:         cfg,
			agent:       "bot-b",
			wantDocID:   "discord:conv:bot-b:th-sib:5-5",
			wantContent: "Casey: ping\nBravo: pong",
			wantContext: "Discord thread th-sib in channel ch-2 — identities: Owner (the user), Bravo (the assistant)",
		},
		{
			name:        "unaliased sibling uses agent slug",
			cfg:         cfg,
			agent:       "bot-c",
			wantDocID:   "discord:conv:bot-c:th-sib:5-5",
			wantContent: "Casey: ping\nbot-c: pong",
			wantContext: "Discord thread th-sib in channel ch-2 — identities: Owner (the user), bot-c (the assistant)",
		},
		{
			name:        "default stack uses AssistantName",
			cfg:         cfg,
			agent:       "aerial",
			wantDocID:   "discord:conv:aerial:th-sib:5-5",
			wantContent: "Casey: ping\nAria: pong",
			wantContext: "Discord thread th-sib in channel ch-2 — identities: Owner (the user), Aria (the assistant)",
		},
		{
			name:        "default stack with empty AssistantName falls back to Assistant",
			cfg:         hindsightResolvedConfig{HindsightConfig: config.HindsightConfig{URL: "http://hindsight.test:8888", BankID: "shared-personal"}},
			agent:       "aerial",
			wantDocID:   "discord:conv:aerial:th-sib:5-5",
			wantContent: "casey: ping\nAssistant: pong",
			wantContext: "Discord thread th-sib in channel ch-2",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := buildHindsightConversationBatch(tc.cfg, tc.agent, "th-sib", msgs)
			require.Len(t, req.Items, 1)
			assert.Equal(t, tc.wantDocID, req.DocumentID)
			assert.Equal(t, tc.wantContent, req.Items[0].Content)
			assert.Equal(t, tc.wantContext, req.Items[0].Context)
		})
	}
}

func TestFormatConversationSpeaker_ReservedSiblingName(t *testing.T) {
	t.Parallel()
	cfg := hindsightResolvedConfig{
		AssistantName: "Aria", SpeakerAliases: map[string]string{
			"bot-b": "Bravo",
		},
	}
	tests := []struct {
		name           string
		assistantLabel string
		msg            store.ConversationMessage
		want           string
	}{
		{
			name:           "colliding display name with unaliased sibling gets handle suffix",
			assistantLabel: resolveHindsightAssistantName(cfg, "bot-c"),
			msg:            store.ConversationMessage{AuthorID: "u-555", AuthorName: "imp_user", AuthorGlobalName: "BOT-C"},
			want:           "BOT-C (@imp_user)",
		},
		{
			name:           "colliding display name without distinct handle gets id suffix",
			assistantLabel: resolveHindsightAssistantName(cfg, "bot-c"),
			msg:            store.ConversationMessage{AuthorID: "u-556", AuthorName: "bot-c", AuthorGlobalName: "bot-c"},
			want:           "bot-c (id:u-556)",
		},
		{
			name:           "non-colliding display name stays unchanged",
			assistantLabel: resolveHindsightAssistantName(cfg, "bot-c"),
			msg:            store.ConversationMessage{AuthorID: "u-557", AuthorName: "pat", AuthorGlobalName: "Pat Doe"},
			want:           "Pat Doe",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, formatConversationSpeaker(cfg, tc.assistantLabel, tc.msg))
		})
	}
}

func TestServer_AdminHindsightBackfill_RBAC(t *testing.T) {
	assertAdminBackfillRBAC(t, "/admin/hindsight-backfill")
}

func TestServer_AdminHindsightBackfill(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	h := NewToolHandler(&config.Config{}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
	srv := NewServer(h, nil)
	routes := srv.Routes()

	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		req := httptest.NewRequest(method, "/admin/hindsight-backfill", http.NoBody)
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code, "method=%s body=%s", method, rec.Body.String())
	}

	var gotStartReq StartHindsightBackfillRequest
	var gotStartReqID, gotCancelReqID string
	startCalled := false
	srv.SetHindsightBackfillHooks(HindsightBackfillHooks{
		Start: func(_ context.Context, req StartHindsightBackfillRequest, requestID string) (HindsightBackfillStatus, error) {
			startCalled = true
			gotStartReq = req
			gotStartReqID = requestID
			return hindsightBackfillStatusFromState(HindsightBackfillState{RunID: "hb-1", Active: true, Phase: hindsightBackfillPhaseDiscord, EndRowID: req.EndRowID}, 0), nil
		},
		Status: func(_ context.Context) (HindsightBackfillStatus, error) {
			return hindsightBackfillStatusFromState(HindsightBackfillState{RunID: "hb-1", Active: true, Phase: hindsightBackfillPhaseEmailSent, CursorRowID: 42}, 5), nil
		},
		Cancel: func(_ context.Context, requestID string) (HindsightBackfillStatus, error) {
			gotCancelReqID = requestID
			return hindsightBackfillStatusFromState(HindsightBackfillState{RunID: "hb-1", Active: false}, 0), nil
		},
	})
	routes = srv.Routes()

	// Verify the hindsight validator is wired and rejects invalid requests before calling Start.
	invalidReq := httptest.NewRequest(http.MethodPost, "/admin/hindsight-backfill", strings.NewReader(`{"include_discord":false,"include_email":false}`))
	invalidRec := httptest.NewRecorder()
	routes.ServeHTTP(invalidRec, invalidReq)
	require.Equal(t, http.StatusBadRequest, invalidRec.Code, "resp=%s", invalidRec.Body.String())
	assert.False(t, startCalled)

	postReq := httptest.NewRequest(http.MethodPost, "/admin/hindsight-backfill", strings.NewReader(`{"after_row_id":5,"end_row_id":100,"max_threads_per_batch":4,"max_turns_per_batch":50,"email_days":30,"pace_seconds":20}`))
	postReq.Header.Set("X-Request-ID", "req-hb-start-1")
	postRec := httptest.NewRecorder()
	routes.ServeHTTP(postRec, postReq)
	require.Equal(t, http.StatusOK, postRec.Code, "body: %s", postRec.Body.String())
	assert.True(t, startCalled)
	assert.Equal(t, int64(5), gotStartReq.AfterRowID)
	assert.Equal(t, int64(100), gotStartReq.EndRowID)
	assert.Equal(t, 30, gotStartReq.EmailDays)
	assert.Equal(t, "req-hb-start-1", gotStartReqID)

	getReq := httptest.NewRequest(http.MethodGet, "/admin/hindsight-backfill", http.NoBody)
	getRec := httptest.NewRecorder()
	routes.ServeHTTP(getRec, getReq)
	require.Equal(t, http.StatusOK, getRec.Code)
	assert.Contains(t, getRec.Body.String(), `"seen_email_count":5`)
	assert.Contains(t, getRec.Body.String(), `"phase":"email_sent"`)

	delReq := httptest.NewRequest(http.MethodDelete, "/admin/hindsight-backfill", http.NoBody)
	delReq.Header.Set("X-Request-ID", "req-hb-cancel-1")
	delRec := httptest.NewRecorder()
	routes.ServeHTTP(delRec, delReq)
	require.Equal(t, http.StatusOK, delRec.Code)
	assert.Equal(t, "req-hb-cancel-1", gotCancelReqID)
	assert.Contains(t, delRec.Body.String(), `"active":false`)
}

type transientOnceEmailClient struct {
	searchFunc    func(query, pageToken string) ([]EmailMessageHeader, string, error)
	getThreadFunc func(threadID string) (*EmailThread, error)
}

func (c *transientOnceEmailClient) SearchMessages(_ context.Context, _, query string, _ int, pageToken string) ([]EmailMessageHeader, string, error) {
	return c.searchFunc(query, pageToken)
}

func (c *transientOnceEmailClient) GetThreadContent(_ context.Context, _, threadID string) (*EmailThread, error) {
	return c.getThreadFunc(threadID)
}

func (*transientOnceEmailClient) Close() error { return nil }

func TestHindsightBackfill_DynamicAliasesAndEnrichment(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	require.NoError(t, s.UpsertEntityGraph(t.Context(), store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Jordan Taylor", Kind: "person", Aliases: []string{"100000000000000001", "jordan@example.com"}},
			{CanonicalName: "Acme Corp", Kind: "org", Aliases: []string{"acme_hq"}},
		},
	}))
	seedConvMsgs(t, db, testConvMsg{
		id: "bf-dyn-1", rowID: 5, threadID: "th-bf-dyn", channelID: "ch-gen",
		authorID: "100000000000000001", authorName: "j_alt", content: "Loop in acme_hq today", age: time.Hour,
	})
	emailClient := &stubHindsightEmailClient{
		threads: map[string]*EmailThread{
			"em-bf-dyn": {
				ThreadID: "em-bf-dyn",
				Subject:  "Invoice",
				Messages: []EmailThreadMessage{{From: "Old Name <jordan@example.com>", To: "owner@example.com", Body: "Sent to acme_hq"}},
			},
		},
	}
	hCfg := testHindsightConfig()
	bf := NewHindsightBackfill(NewWorker(WorkerConfig{
		Store:       s,
		Stack:       "aerial",
		EmailClient: emailClient,
		Hindsight:   hCfg,
	}))

	hDiscord := newHindsightBackfillHarness(t, "aerial")
	st := HindsightBackfillState{
		RunID:              "r-dyn",
		Active:             true,
		Phase:              hindsightBackfillPhaseDiscord,
		IncludeDiscord:     true,
		EndRowID:           5,
		MaxThreadsPerBatch: 3,
		MaxTurnsPerBatch:   10,
		PaceSeconds:        10,
	}
	require.NoError(t, bf.stepDiscord(hDiscord.ObjCtx, "aerial", "aerial", st))
	var discordReq HindsightRetainRequest
	for _, send := range hDiscord.Sends() {
		if send.Service == hindsightRetainServiceName {
			req, ok := send.Input.(HindsightRetainRequest)
			require.True(t, ok)
			discordReq = req
		}
	}
	require.Len(t, discordReq.Items, 1)
	assert.Contains(t, discordReq.Items[0].Content, "Jordan Taylor: Loop in acme_hq today")
	assert.Contains(t, discordReq.Items[0].Context, "aliases: acme_hq=Acme Corp")
	assert.Equal(t, []HindsightEntityInput{{Text: "Acme Corp", Type: "ORG"}, {Text: "Jordan Taylor", Type: "PERSON"}}, discordReq.Items[0].Entities)

	hEmail := newHindsightBackfillHarness(t, "aerial")
	emState := HindsightBackfillState{RunID: "r-dyn-em", Active: true, Phase: hindsightBackfillPhaseEmailPrimary}
	seen := map[string]string{}
	protected := map[string]struct{}{}
	require.NoError(t, bf.dispatchEmailBatch(hEmail.ObjCtx, &emState, seen, protected, config.EmailIngestionConfig{UserEmail: "owner@example.com"}, hCfg, []EmailCandidate{
		{ThreadID: "em-bf-dyn", LatestMessageID: "m-1", IsSent: true},
	}))
	require.Len(t, hEmail.Sends(), 1)
	emReq, ok := hEmail.Sends()[0].Input.(HindsightRetainRequest)
	require.True(t, ok)
	assert.Contains(t, emReq.Items[0].Content, "From: Jordan Taylor\n")
	assert.Contains(t, emReq.Items[0].Context, "aliases: acme_hq=Acme Corp")
	assert.Equal(t, []HindsightEntityInput{{Text: "Acme Corp", Type: "ORG"}, {Text: "Jordan Taylor", Type: "PERSON"}}, emReq.Items[0].Entities)
}
