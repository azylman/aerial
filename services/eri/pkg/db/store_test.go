package db

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveAgentName(t *testing.T) {
	tests := []struct {
		name      string
		candidate string
		envVal    string
		want      string
	}{
		{
			name:      "explicit candidate takes precedence",
			candidate: "custom-agent",
			envVal:    "ignored-agent",
			want:      "custom-agent",
		},
		{
			name:      "uppercase candidate normalized to lowercase",
			candidate: "  Custom_Agent  ",
			envVal:    "ignored-agent",
			want:      "custom_agent",
		},
		{
			name:      "invalid candidate falls back to default",
			candidate: "bad agent!",
			envVal:    "ignored-agent",
			want:      DefaultAgent,
		},
		{
			name:      "whitespace candidate falls back to env",
			candidate: "   ",
			envVal:    "Env-Agent",
			want:      "env-agent",
		},
		{
			name:      "empty candidate and empty env defaults to DefaultAgent",
			candidate: "",
			envVal:    "",
			want:      DefaultAgent,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AGENT_NAME", tc.envVal)
			assert.Equal(t, tc.want, ResolveAgentName(tc.candidate), "ResolveAgentName(%q) with env=%q", tc.candidate, tc.envVal)
		})
	}
}

func assertIsolatedMessageContent(ctx context.Context, t *testing.T, s Store, msgID, wantContent, wantAgent string) {
	t.Helper()
	msg, err := s.GetMessage(ctx, msgID)
	require.NoError(t, err, "GetMessage(%q)", msgID)
	require.NotNil(t, msg, "GetMessage(%q)", msgID)
	assert.Equal(t, wantContent, msg.Content, "message %q content", msgID)
	assert.Equal(t, wantAgent, msg.Agent, "message %q agent", msgID)
}

func TestStore_MultiAgentIsolation_Messages(t *testing.T) {
	t.Parallel()
	database := newTestDB(t)
	storeAlpha := NewSQLStore(database).WithAgent("agent-alpha")
	storeBeta := NewSQLStore(database).WithAgent("agent-beta")
	ctx := context.Background()

	tests := []struct {
		name         string
		sharedMsgID  string
		alphaOnlyID  string
		threadID     string
		alphaContent string
		betaContent  string
	}{
		{
			name:         "shared message id in same thread without collision",
			sharedMsgID:  "msg-collision-100",
			alphaOnlyID:  "msg-alpha-only-100",
			threadID:     "thread-shared-200",
			alphaContent: "Alpha instruction turn",
			betaContent:  "Beta instruction turn",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, storeAlpha.InsertMessage(ctx, Message{
				ID:        tc.sharedMsgID,
				ThreadID:  tc.threadID,
				Content:   tc.alphaContent,
				Status:    StatusPending,
				CreatedAt: time.Now().UTC(),
			}), "storeAlpha.InsertMessage")

			require.NoError(t, storeAlpha.InsertMessage(ctx, Message{
				ID:        tc.alphaOnlyID,
				ThreadID:  tc.threadID,
				Content:   "Alpha only message",
				Status:    StatusPending,
				CreatedAt: time.Now().UTC(),
			}), "storeAlpha.InsertMessage alpha-only")
			gotAlpha, err := storeAlpha.GetMessage(ctx, tc.alphaOnlyID)
			require.NoError(t, err, "storeAlpha.GetMessage alpha-only")
			require.NotNil(t, gotAlpha, "storeAlpha.GetMessage alpha-only")
			gotBeta, err := storeBeta.GetMessage(ctx, tc.alphaOnlyID)
			require.NoError(t, err, "storeBeta.GetMessage alpha-only")
			require.Nil(t, gotBeta, "storeBeta.GetMessage alpha-only")

			require.NoError(t, storeBeta.InsertMessage(ctx, Message{
				ID:        tc.sharedMsgID,
				ThreadID:  tc.threadID,
				Content:   tc.betaContent,
				Status:    StatusPending,
				CreatedAt: time.Now().UTC(),
			}), "storeBeta.InsertMessage")

			assertIsolatedMessageContent(ctx, t, storeAlpha, tc.sharedMsgID, tc.alphaContent, "agent-alpha")
			assertIsolatedMessageContent(ctx, t, storeBeta, tc.sharedMsgID, tc.betaContent, "agent-beta")
		})
	}
}

func TestStore_MultiAgentIsolation_Sessions(t *testing.T) {
	t.Parallel()
	database := newTestDB(t)
	storeAlpha := NewSQLStore(database).WithAgent("agent-alpha")
	storeBeta := NewSQLStore(database).WithAgent("agent-beta")
	ctx := context.Background()

	tests := []struct {
		name         string
		threadID     string
		alphaConvID  string
		betaConvID   string
		alphaSummary string
		betaSummary  string
	}{
		{
			name:         "independent session and summaries on same thread",
			threadID:     "thread-sess-iso-1",
			alphaConvID:  "conv-alpha-001",
			betaConvID:   "conv-beta-001",
			alphaSummary: "Alpha summary 1",
			betaSummary:  "Beta summary 1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, storeAlpha.SaveSessionID(ctx, tc.threadID, tc.alphaConvID), "storeAlpha.SaveSessionID")
			require.NoError(t, storeBeta.SaveSessionID(ctx, tc.threadID, tc.betaConvID), "storeBeta.SaveSessionID")

			sessA, getErrA := storeAlpha.GetSessionID(ctx, tc.threadID)
			assert.NoError(t, getErrA, "storeAlpha.GetSessionID")
			assert.Equal(t, tc.alphaConvID, sessA, "storeAlpha.GetSessionID")
			sessB, getErrB := storeBeta.GetSessionID(ctx, tc.threadID)
			assert.NoError(t, getErrB, "storeBeta.GetSessionID")
			assert.Equal(t, tc.betaConvID, sessB, "storeBeta.GetSessionID")

			require.NoError(t, storeAlpha.SaveThreadSummary(ctx, tc.threadID, tc.alphaSummary, "msg-1"), "storeAlpha.SaveThreadSummary")
			require.NoError(t, storeBeta.SaveThreadSummary(ctx, tc.threadID, tc.betaSummary, "msg-1"), "storeBeta.SaveThreadSummary")

			sumA, _, getSumErrA := storeAlpha.GetThreadSummary(ctx, tc.threadID)
			assert.NoError(t, getSumErrA, "storeAlpha.GetThreadSummary")
			assert.Equal(t, tc.alphaSummary, sumA, "storeAlpha.GetThreadSummary")
			sumB, _, getSumErrB := storeBeta.GetThreadSummary(ctx, tc.threadID)
			assert.NoError(t, getSumErrB, "storeBeta.GetThreadSummary")
			assert.Equal(t, tc.betaSummary, sumB, "storeBeta.GetThreadSummary")
		})
	}
}

func TestStore_MultiAgentIsolation_TurnCounts(t *testing.T) {
	t.Parallel()
	database := newTestDB(t)
	storeAlpha := NewSQLStore(database).WithAgent("agent-alpha")
	storeBeta := NewSQLStore(database).WithAgent("agent-beta")
	ctx := context.Background()

	tests := []struct {
		name          string
		threadID      string
		alphaSteps    int
		betaSteps     int
		wantAlphaTurn int
		wantBetaTurn  int
	}{
		{
			name:          "independent turn increments",
			threadID:      "thread-turns-1",
			alphaSteps:    2,
			betaSteps:     1,
			wantAlphaTurn: 2,
			wantBetaTurn:  1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for range tc.alphaSteps {
				_, incErr := storeAlpha.IncrementSessionTurnCount(ctx, tc.threadID)
				require.NoError(t, incErr, "storeAlpha increment")
			}
			for range tc.betaSteps {
				_, incErr := storeBeta.IncrementSessionTurnCount(ctx, tc.threadID)
				require.NoError(t, incErr, "storeBeta increment")
			}

			countA, errA := storeAlpha.GetSessionTurnCount(ctx, tc.threadID)
			assert.NoError(t, errA, "storeAlpha turn count")
			assert.Equal(t, tc.wantAlphaTurn, countA, "storeAlpha turn count")
			countB, errB := storeBeta.GetSessionTurnCount(ctx, tc.threadID)
			assert.NoError(t, errB, "storeBeta turn count")
			assert.Equal(t, tc.wantBetaTurn, countB, "storeBeta turn count")
		})
	}
}

func TestStore_MultiAgentIsolation_Records(t *testing.T) {
	t.Parallel()
	database := newTestDB(t)
	storeAlpha := NewSQLStore(database).WithAgent("agent-alpha")
	storeBeta := NewSQLStore(database).WithAgent("agent-beta")
	ctx := context.Background()

	tests := []struct {
		name, msgID, threadID string
	}{
		{name: "by-id record ops never touch another agent's rows", msgID: "msg-rec-1", threadID: "thread-rec-1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, storeAlpha.InsertMessage(ctx, Message{ID: tc.msgID, ThreadID: tc.threadID, Status: StatusProcessing}), "InsertMessage")
			ids, err := storeBeta.FailMessagesIfActive(ctx, []string{tc.msgID}, "x")
			assert.NoError(t, err, "beta FailMessagesIfActive")
			assert.Empty(t, ids, "beta FailMessagesIfActive")
			ids, err = storeBeta.RequeueProcessingMessages(ctx, []string{tc.msgID}, "x")
			assert.NoError(t, err, "beta RequeueProcessingMessages")
			assert.Empty(t, ids, "beta RequeueProcessingMessages")
			_, err = storeBeta.BeginMessageAttempt(ctx, tc.msgID, 1)
			assert.ErrorIs(t, err, ErrRecordNotFound, "beta BeginMessageAttempt")
			msgs, err := storeBeta.GetMessagesByID(ctx, []string{tc.msgID})
			assert.NoError(t, err, "beta GetMessagesByID")
			assert.Empty(t, msgs, "beta GetMessagesByID")
			assertIsolatedMessageContent(ctx, t, storeAlpha, tc.msgID, "", "agent-alpha")
			msg, err := storeAlpha.GetMessage(ctx, tc.msgID)
			require.NoError(t, err, "storeAlpha.GetMessage(%q)", tc.msgID)
			require.NotNil(t, msg, "storeAlpha.GetMessage(%q)", tc.msgID)
			assert.Equal(t, StatusProcessing, msg.Status, "alpha row changed status")
			assert.Equal(t, 0, msg.RetryCount, "alpha row changed retry")
			assert.Equal(t, 0, msg.RestartCount, "alpha row changed restart")
		})
	}
}
