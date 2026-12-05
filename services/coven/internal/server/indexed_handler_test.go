package server

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
)

func indexedTestEvent(t *testing.T, stack, threadID string) []byte {
	t.Helper()
	ev := pubsub.TranscriptsIndexedEvent{
		Stack:        stack,
		SessionID:    "sess-1",
		ThreadID:     threadID,
		FirstStep:    0,
		LastStep:     9,
		StepsIndexed: 10,
		Final:        true,
	}
	data, err := json.Marshal(ev)
	require.NoError(t, err, "marshal event")
	return data
}

func TestHandleTranscriptsIndexedEvent(t *testing.T) {
	tests := []struct {
		name           string
		data           string
		dataFromHelper bool
		eventStack     string
		eventThread    string
		stack          string
		delivered      uint64
		extractErr     error
		termErr        error
		nakErr         error
		wantErr        bool
		wantTermed     bool
		wantNaked      bool
		wantNakDelay   time.Duration
		wantCalls      int
	}{
		{
			name:       "undecodable terms without retry",
			data:       `{not json`,
			stack:      "aerial",
			wantTermed: true,
			wantCalls:  0,
		},
		{
			name:       "undecodable term error handled cleanly",
			data:       `{not json`,
			stack:      "aerial",
			termErr:    errors.New("term failed"),
			wantTermed: true,
			wantCalls:  0,
		},
		{
			name:           "empty thread acks without extract",
			dataFromHelper: true,
			eventStack:     "aerial",
			eventThread:    "   ",
			stack:          "aerial",
			wantCalls:      0,
		},
		{
			name:           "foreign stack skips without extract",
			dataFromHelper: true,
			eventStack:     "other",
			eventThread:    "th-1",
			stack:          "aerial",
			wantCalls:      0,
		},
		{
			name:           "matching stack extracts",
			dataFromHelper: true,
			eventStack:     "aerial",
			eventThread:    "th-1",
			stack:          "aerial",
			wantCalls:      1,
		},
		{
			name:           "empty event stack matches configured stack",
			dataFromHelper: true,
			eventStack:     "",
			eventThread:    "th-1",
			stack:          "aerial",
			wantCalls:      1,
		},
		{
			name:           "extract error naks forever without term",
			dataFromHelper: true,
			eventStack:     "aerial",
			eventThread:    "th-1",
			stack:          "aerial",
			delivered:      3,
			extractErr:     errors.New("boom"),
			wantErr:        true,
			wantNaked:      true,
			wantNakDelay:   4 * time.Second,
			wantCalls:      1,
		},
		{
			name:           "extract error with nak failure returns extract error",
			dataFromHelper: true,
			eventStack:     "aerial",
			eventThread:    "th-1",
			stack:          "aerial",
			delivered:      1,
			extractErr:     errors.New("boom"),
			nakErr:         errors.New("nak failed"),
			wantErr:        true,
			wantNaked:      true,
			wantNakDelay:   1 * time.Second,
			wantCalls:      1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.data)
			if tc.dataFromHelper {
				data = indexedTestEvent(t, tc.eventStack, tc.eventThread)
			}
			msg := &pubsubtest.Message{Payload: data, Delivered: tc.delivered, TermErr: tc.termErr, NakErr: tc.nakErr}
			calls := 0
			retErr := tc.extractErr
			extract := func(_ context.Context, _, _, _ string) error {
				calls++
				return retErr
			}
			err := HandleTranscriptsIndexed(context.Background(), msg, tc.stack, "", extract)
			if tc.wantErr {
				require.Error(t, err, "HandleTranscriptsIndexed()")
			} else {
				require.NoError(t, err, "HandleTranscriptsIndexed()")
			}
			assert.Equal(t, tc.wantTermed, msg.Termed(), "termed")
			nakDelay, naked := msg.NakDelay()
			assert.Equal(t, tc.wantNaked, naked, "naked")
			if tc.wantNaked {
				assert.Equal(t, tc.wantNakDelay, nakDelay, "nakDelay")
			}
			assert.Equal(t, tc.wantCalls, calls, "extract calls")
		})
	}
}

type mockRecordedPublishBus struct {
	pubsub.Bus

	publishedSubject string
	publishedMsgID   string
	publishedData    any
	publishCalls     int
}

func (m *mockRecordedPublishBus) Publish(ctx context.Context, subject, msgID string, data any) error {
	m.publishCalls++
	m.publishedSubject = subject
	m.publishedMsgID = msgID
	m.publishedData = data
	return m.Bus.Publish(ctx, subject, msgID, data)
}

func TestNewTranscriptsIndexedHandler(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		eventAgent  string
		eventStack  string
		threadID    string
		stack       string
		wantPub     bool
		wantSubject string
		wantMsgID   string
	}{
		{
			name:        "matching agent publishes coalesced job",
			eventAgent:  "agent-alpha",
			threadID:    "th-1",
			stack:       "agent-alpha",
			wantPub:     true,
			wantSubject: "aerial.coalesced.coven_extract.agent-alpha.th-1",
			wantMsgID:   "coven:extract:agent-alpha:th-1:sess-1:3-7:1767225600000",
		},
		{
			name:        "fallback to event stack matches",
			eventAgent:  "",
			eventStack:  "agent-beta",
			threadID:    "th-2",
			stack:       "agent-beta",
			wantPub:     true,
			wantSubject: "aerial.coalesced.coven_extract.agent-beta.th-2",
			wantMsgID:   "coven:extract:agent-beta:th-2:sess-1:3-7:1767225600000",
		},
		{
			name:       "mismatched agent skips publishing",
			eventAgent: "aerial",
			threadID:   "th-3",
			stack:      "agent-alpha",
			wantPub:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			memBus := pubsubtest.NewMemoryBus()
			defer memBus.Close()

			bus := &mockRecordedPublishBus{Bus: memBus}
			handler := newTranscriptsIndexedHandler(bus, tc.stack)
			ev := pubsub.TranscriptsIndexedEvent{
				Agent:     tc.eventAgent,
				Stack:     tc.eventStack,
				ThreadID:  tc.threadID,
				SessionID: "sess-1",
				FirstStep: 3,
				LastStep:  7,
				FileMtime: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			}
			data, err := json.Marshal(ev)
			require.NoError(t, err, "marshal error")
			msg := &pubsubtest.Message{Payload: data}

			err = handler(context.Background(), msg)
			require.NoError(t, err, "handler returned unexpected error")
			require.Equal(t, tc.wantPub, bus.publishCalls > 0, "publishCalls = %d", bus.publishCalls)
			if tc.wantPub {
				require.Equal(t, tc.wantSubject, bus.publishedSubject, "published subject")
				args, ok := bus.publishedData.(CovenExtractJobArgs)
				require.True(t, ok, "expected CovenExtractJobArgs, got %T", bus.publishedData)
				require.Equal(t, tc.stack, args.Agent, "published args Agent")
				require.Equal(t, tc.threadID, args.ThreadID, "published args ThreadID")
				require.Equal(t, tc.wantMsgID, bus.publishedMsgID, "published msgID")
			}
		})
	}
}

func TestExtractEventMsgID(t *testing.T) {
	t.Parallel()
	mtime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		agent string
		ev    pubsub.TranscriptsIndexedEvent
		want  string
	}{
		{name: "batch identity", agent: "aerial", ev: pubsub.TranscriptsIndexedEvent{SessionID: "s1", FirstStep: 1, LastStep: 4, FileMtime: mtime}, want: "coven:extract:aerial:th:s1:1-4:1767225600000"},
		{name: "next batch differs", agent: "aerial", ev: pubsub.TranscriptsIndexedEvent{SessionID: "s1", FirstStep: 5, LastStep: 9, FileMtime: mtime}, want: "coven:extract:aerial:th:s1:5-9:1767225600000"},
		{name: "final flag does not split a re-published batch", agent: "aerial", ev: pubsub.TranscriptsIndexedEvent{SessionID: "s1", FirstStep: 1, LastStep: 4, FileMtime: mtime, Final: true}, want: "coven:extract:aerial:th:s1:1-4:1767225600000"},
		{name: "rewritten transcript gets new key", agent: "agent-alpha", ev: pubsub.TranscriptsIndexedEvent{SessionID: "s1", FirstStep: 1, LastStep: 4, FileMtime: mtime.Add(time.Second)}, want: "coven:extract:agent-alpha:th:s1:1-4:1767225601000"},
		{name: "zero mtime is stable", agent: "aerial", ev: pubsub.TranscriptsIndexedEvent{SessionID: "s2"}, want: "coven:extract:aerial:th:s2:0-0:-62135596800000"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, extractEventMsgID(tc.agent, "th", tc.ev), "extractEventMsgID()")
		})
	}
}

func TestParseCovenExtractSubject(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		subject      string
		wantAgent    string
		wantThreadID string
		wantOK       bool
	}{
		{
			name:         "valid 5-token subject alpha",
			subject:      "aerial.coalesced.coven_extract.agent-alpha.th-100",
			wantAgent:    "agent-alpha",
			wantThreadID: "th-100",
			wantOK:       true,
		},
		{
			name:         "valid 5-token subject beta",
			subject:      "aerial.coalesced.coven_extract.agent-beta.th-200",
			wantAgent:    "agent-beta",
			wantThreadID: "th-200",
			wantOK:       true,
		},
		{
			name:    "too few tokens",
			subject: "aerial.coalesced.coven_extract.agent-alpha",
			wantOK:  false,
		},
		{
			name:    "too many tokens",
			subject: "aerial.coalesced.coven_extract.agent-alpha.th-100.extra",
			wantOK:  false,
		},
		{
			name:    "wrong prefix",
			subject: "other.coalesced.coven_extract.agent-alpha.th-100",
			wantOK:  false,
		},
		{
			name:    "invalid agent slug",
			subject: "aerial.coalesced.coven_extract.Agent_Alpha.th-100",
			wantOK:  false,
		},
		{
			name:    "agent slug ending in hyphen rejected",
			subject: "aerial.coalesced.coven_extract.agent-.th-100",
			wantOK:  false,
		},
		{
			name:    "agent slug over 63 chars rejected",
			subject: "aerial.coalesced.coven_extract.aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.th-100",
			wantOK:  false,
		},
		{
			name:    "empty thread",
			subject: "aerial.coalesced.coven_extract.agent-alpha.   ",
			wantOK:  false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotAgent, gotThread, ok := ParseCovenExtractSubject(tc.subject)
			require.Equal(t, tc.wantOK, ok, "ParseCovenExtractSubject(%q) ok", tc.subject)
			if ok {
				assert.Equal(t, tc.wantAgent, gotAgent, "ParseCovenExtractSubject(%q) agent", tc.subject)
				assert.Equal(t, tc.wantThreadID, gotThread, "ParseCovenExtractSubject(%q) thread", tc.subject)
			}
		})
	}
}

func TestNewTranscriptsIndexedHandler_RoleAll(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		eventAgent  string
		threadID    string
		role        string
		wantPub     bool
		wantSubject string
	}{
		{
			name:        "role all accepts agent-alpha",
			eventAgent:  "agent-alpha",
			threadID:    "th-alpha-1",
			role:        "all",
			wantPub:     true,
			wantSubject: "aerial.coalesced.coven_extract.agent-alpha.th-alpha-1",
		},
		{
			name:        "role all accepts agent-beta",
			eventAgent:  "agent-beta",
			threadID:    "th-beta-1",
			role:        "all",
			wantPub:     true,
			wantSubject: "aerial.coalesced.coven_extract.agent-beta.th-beta-1",
		},
		{
			name:       "role all rejects invalid slug",
			eventAgent: "INVALID_SLUG!",
			threadID:   "th-bad",
			role:       "all",
			wantPub:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			memBus := pubsubtest.NewMemoryBus()
			defer memBus.Close()

			bus := &mockRecordedPublishBus{Bus: memBus}
			handler := newTranscriptsIndexedHandler(bus, "aerial", tc.role)
			ev := pubsub.TranscriptsIndexedEvent{
				Agent:    tc.eventAgent,
				ThreadID: tc.threadID,
			}
			data, err := json.Marshal(ev)
			require.NoError(t, err, "marshal error")
			msg := &pubsubtest.Message{Payload: data}

			err = handler(context.Background(), msg)
			require.NoError(t, err, "handler returned unexpected error")
			require.Equal(t, tc.wantPub, bus.publishCalls > 0, "publishCalls = %d", bus.publishCalls)
			if tc.wantPub {
				require.Equal(t, tc.wantSubject, bus.publishedSubject, "published subject")
			}
		})
	}
}
