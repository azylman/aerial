package queue

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
	"github.com/azylman/aerial/services/eri/pkg/classifier"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
	"github.com/azylman/aerial/services/eri/pkg/runner"
	"github.com/azylman/aerial/services/eri/pkg/session"
)

func insertMessage(store db.Store, msg db.Message) error {
	if store == nil {
		return nil
	}
	return store.InsertMessage(context.Background(), msg)
}

func getMessage(store db.Store, id string) (*db.Message, error) {
	if store == nil {
		return nil, nil
	}
	return store.GetMessage(context.Background(), id)
}

func saveSessionID(store db.Store, threadID, sessionID string) error {
	if store == nil {
		return nil
	}
	return store.SaveSessionID(context.Background(), threadID, sessionID)
}

func getSessionID(store db.Store, threadID string) (string, error) {
	if store == nil {
		return "", nil
	}
	return store.GetSessionID(context.Background(), threadID)
}

func getPreviousSessionID(store db.Store, threadID string) (string, error) {
	if store == nil {
		return "", nil
	}
	return store.GetPreviousSessionID(context.Background(), threadID)
}

func newMockHaroOneShotBus(t testing.TB) (pubsub.Bus, func(threadID string) []oneShotScheduleRequest) {
	t.Helper()
	var mu sync.Mutex
	var requests []oneShotScheduleRequest

	memBus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })

	ctx := context.Background()
	require.NoError(t, pubsub.EnsureCoreStreams(ctx, memBus), "EnsureCoreStreams")

	cond := sync.NewCond(&mu)

	_, err := memBus.Subscribe(ctx, "aerial.jobs.haro.oneshot", "test-oneshot-mock-sub", func(_ context.Context, msg pubsub.Message) error {
		var args pubsub.HaroOneShotJobArgs
		if err := json.Unmarshal(msg.Data(), &args); err != nil {
			return err
		}
		mu.Lock()
		requests = append(requests, oneShotScheduleRequest{
			ID:       args.ID,
			ThreadID: args.ThreadID,
			Prompt:   args.Prompt,
			Effort:   args.Effort,
			RunAt:    args.RunAt,
		})
		cond.Broadcast()
		mu.Unlock()
		return nil
	})
	require.NoError(t, err, "Subscribe")

	getter := func(threadID string) []oneShotScheduleRequest {
		mu.Lock()
		defer mu.Unlock()
		for len(requests) == 0 {
			// Wait with a goroutine-backed timeout broadcast so cond.Wait does not block forever
			timeout := time.AfterFunc(500*time.Millisecond, func() {
				mu.Lock()
				cond.Broadcast()
				mu.Unlock()
			})
			cond.Wait()
			timeout.Stop()
			break
		}
		var res []oneShotScheduleRequest
		for _, req := range requests {
			if threadID == "" || req.ThreadID == threadID {
				res = append(res, req)
			}
		}
		return res
	}
	return memBus, getter
}

func getSessionTurnCount(store db.Store, sessionKey string) (int, error) {
	if store == nil {
		return 0, nil
	}
	return store.GetSessionTurnCount(context.Background(), sessionKey)
}

func incrementSessionTurnCount(store db.Store, sessionKey string) (int, error) {
	if store == nil {
		return 0, nil
	}
	return store.IncrementSessionTurnCount(context.Background(), sessionKey)
}

func getThreadSummary(store db.Store, threadID string) (string, string, error) {
	if store == nil {
		return "", "", nil
	}
	return store.GetThreadSummary(context.Background(), threadID)
}

func saveThreadSummary(store db.Store, threadID, summary, lastMsgID string) error {
	if store == nil {
		return nil
	}
	return store.SaveThreadSummary(context.Background(), threadID, summary, lastMsgID)
}

func rotateSessionID(store db.Store, sessionKey, newSessionID string) error {
	if store == nil {
		return nil
	}
	return store.RotateSessionID(context.Background(), sessionKey, newSessionID)
}

func noopDelivery(s *discordgo.Session, channelID, text string) error { return nil }
func noopTyping(s *discordgo.Session, channelID string) func()        { return func() {} }

func waitForCompletion(t testing.TB, doneCh <-chan struct{}, timeout time.Duration, msg string) {
	t.Helper()
	select {
	case <-doneCh:
	case <-time.After(timeout):
		require.FailNow(t, "timed out waiting for completion: "+msg)
	}
}

func mockJSONResponseWithUsage(convID, responseText string, usage runner.TokenUsage) string {
	if convID == "" {
		convID = uuid.New().String()
	}
	payload, err := json.Marshal(map[string]any{
		"conversation_id": convID, "status": "SUCCESS", "response": responseText,
		"duration_seconds": 1.0, "num_turns": 1, "usage": usage,
	})
	if err != nil {
		panic(err)
	}
	return string(payload)
}

func mockMultiTurnJSONResponse(convID, responseText string, numTurns int) string {
	if convID == "" {
		convID = uuid.New().String()
	}
	payload, err := json.Marshal(map[string]any{
		"conversation_id": convID, "status": "SUCCESS", "response": responseText,
		"duration_seconds": 1.0, "num_turns": numTurns,
	})
	if err != nil {
		panic(err)
	}
	return string(payload)
}

type mockRunnerStep struct {
	convID          string
	response        string
	rawStdout       string
	returnRawStdout bool
	stderr          string
	exitCode        int
	errMsg          string
	panicMsg        string
	writeTranscript bool
}

func writeMockRunnerTranscript(tmpHome, convID string) error {
	sessDir := filepath.Join(tmpHome, ".gemini", "antigravity-cli", "brain", convID)
	if err := os.MkdirAll(filepath.Join(sessDir, ".system_generated", "logs"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(sessDir, ".system_generated", "logs", "transcript.jsonl"), []byte(`{"step_index":0}`+"\n"), 0o644); err != nil {
		return err
	}
	cliPbDir := filepath.Join(tmpHome, ".gemini", "antigravity-cli", "conversations")
	if err := os.MkdirAll(cliPbDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(cliPbDir, convID+".pb"), []byte("mock-pb"), 0o644); err != nil {
		return err
	}
	now := time.Now()
	return os.Chtimes(sessDir, now, now)
}

func execMockRunnerStep(step mockRunnerStep, tmpHome, sessionID string) (string, string, int, error) {
	if step.panicMsg != "" {
		panic(step.panicMsg)
	}
	convID := step.convID
	if convID == "" && sessionID != "" {
		convID = sessionID
	}
	if step.writeTranscript && tmpHome != "" {
		if convID == "" {
			convID = uuid.New().String()
		}
		if err := writeMockRunnerTranscript(tmpHome, convID); err != nil {
			return "", "", 1, err
		}
	}
	if step.errMsg != "" {
		return step.rawStdout, step.stderr, step.exitCode, errors.New(step.errMsg)
	}
	if step.returnRawStdout || step.rawStdout != "" {
		return step.rawStdout, step.stderr, step.exitCode, nil
	}
	stderr := step.stderr
	if stderr == "" && convID != "" {
		stderr = fmt.Sprintf("Starting conversation update stream for %s\n", convID)
	}
	return mockJSONResponse(convID, step.response), stderr, step.exitCode, nil
}

func assertContainsAll(t *testing.T, target string, subs []string, label string) {
	t.Helper()
	for _, s := range subs {
		assert.Contains(t, target, s, "expected %s to contain", label)
	}
}

func assertExcludesAll(t *testing.T, target string, subs []string, label string) {
	t.Helper()
	for _, s := range subs {
		assert.NotContains(t, target, s, "expected %s NOT to contain", label)
	}
}

type workerTestCase struct {
	name, initialSessionID, policyMode, notifierReply, wantStatus, wantSavedSession, wantErrorContains, wantDBContent, wantResponseText string
	useSessionMgr, enqueueAsBurst, checkRunnerCalls, checkTurnCount, checkDeliveryCalls                                                 bool
	seedTurnCount, maxAttempts, wantRunnerCalls, wantRetryCount, wantTurnCount, wantDeliveryCalls                                       int
	seedIdleAge                                                                                                                         time.Duration
	seedTranscriptFiles                                                                                                                 map[string]string
	seedPNGImage                                                                                                                        image.Image
	seedPNGLevel                                                                                                                        png.CompressionLevel
	seedPNGFilename                                                                                                                     string
	messages                                                                                                                            []db.Message
	runnerSteps                                                                                                                         []mockRunnerStep
	wantPassedSessions, wantDeliveredTexts, wantDeliveredSubstrings, wantDeliveredExcludes, wantDeliveredChannels                       []string
	wantAttachments                                                                                                                     []*delivery.Attachment
	wantPromptContains, wantPromptExcludes                                                                                              []string
	wantAttemptPromptContains, wantAttemptPromptExcludes                                                                                map[int][]string
}

func seedWorkerSessionFiles(t *testing.T, tmpHome string, sessMgr *session.Manager, store *db.SQLStore, sqlDB *sql.DB, threadID, sessionID string, seedIdleAge time.Duration, seedTurnCount int) {
	t.Helper()
	sessDir, err := ensureTestSessionDir(sessMgr, sessionID)
	require.NoError(t, err, "ensureTestSessionDir")
	cliPbDir := filepath.Join(tmpHome, ".gemini", "antigravity-cli", "conversations")
	require.NoError(t, os.MkdirAll(cliPbDir, 0o755), "MkdirAll")
	pbFile := filepath.Join(cliPbDir, sessionID+".pb")
	require.NoError(t, os.WriteFile(pbFile, []byte("mock-pb"), 0o644), "WriteFile")
	if seedIdleAge <= 0 {
		return
	}
	idleTime := time.Now().UTC().Add(-seedIdleAge)
	seedSessionInfo(t, store, sqlDB, db.SessionInfo{ThreadID: threadID, InternalSessionID: sessionID, TurnCount: seedTurnCount, CreatedAt: idleTime, UpdatedAt: idleTime})
	require.NoError(t, os.Chtimes(pbFile, idleTime, idleTime), "Chtimes")
	require.NoError(t, os.Chtimes(cliPbDir, idleTime, idleTime), "Chtimes")
	require.NoError(t, os.Chtimes(sessDir, idleTime, idleTime), "Chtimes")
}

func seedWorkerTranscriptFiles(t *testing.T, tmpHome string, seedFiles map[string]string) {
	t.Helper()
	tNow := time.Now().UTC()
	for sessID, fileContent := range seedFiles {
		sessDir := filepath.Join(tmpHome, ".gemini", "antigravity-cli", "brain", sessID, ".system_generated", "logs")
		require.NoError(t, os.MkdirAll(sessDir, 0o755), "MkdirAll")
		err := os.WriteFile(filepath.Join(sessDir, "transcript.jsonl"), []byte(strings.NewReplacer(
			"{{TS0}}", tNow.Format(time.RFC3339Nano), "{{TS1}}", tNow.Add(time.Second).Format(time.RFC3339Nano), "{{TS2}}", tNow.Add(2*time.Second).Format(time.RFC3339Nano),
		).Replace(fileContent)), 0o600)
		require.NoError(t, err, "WriteFile")
	}
}

func initWorkerTestSession(t *testing.T, tc workerTestCase, store *db.SQLStore, sqlDB *sql.DB) (string, *session.Manager, string) {
	t.Helper()
	var tmpHome, threadID string
	var sessMgr *session.Manager
	if tc.useSessionMgr || tc.seedTurnCount > 0 || tc.seedIdleAge > 0 || len(tc.seedTranscriptFiles) > 0 {
		tmpHome = t.TempDir()
		sessMgr = session.New(tmpHome, "")
	}
	if len(tc.messages) > 0 {
		threadID = tc.messages[0].ThreadID
	}
	if tc.initialSessionID != "" {
		require.NoError(t, saveSessionID(store, threadID, tc.initialSessionID), "saveSessionID")
		if sessMgr != nil && len(tc.seedTranscriptFiles) == 0 {
			seedWorkerSessionFiles(t, tmpHome, sessMgr, store, sqlDB, threadID, tc.initialSessionID, tc.seedIdleAge, tc.seedTurnCount)
		}
	}
	seedWorkerTranscriptFiles(t, tmpHome, tc.seedTranscriptFiles)
	return tmpHome, sessMgr, threadID
}

func setupWorkerTestPNG(t *testing.T, tc workerTestCase, steps []mockRunnerStep, wantExcludes []string) ([]mockRunnerStep, []string) {
	t.Helper()
	if tc.seedPNGFilename == "" || tc.seedPNGImage == nil {
		return steps, wantExcludes
	}
	var imgBuf bytes.Buffer
	_ = (&png.Encoder{CompressionLevel: tc.seedPNGLevel}).Encode(&imgBuf, tc.seedPNGImage)
	testImgPath := filepath.Join(t.TempDir(), tc.seedPNGFilename)
	require.NoError(t, os.WriteFile(testImgPath, imgBuf.Bytes(), 0o600), "WriteFile")
	for i := range steps {
		steps[i].response = strings.ReplaceAll(steps[i].response, "{{IMAGE_PATH}}", testImgPath)
	}
	wantExcludes = append(wantExcludes, testImgPath)
	return steps, wantExcludes
}

// runWorkerExecDispatches runs the rows' messages as TurnRunner turns: one burst turn over every
// message when enqueueAsBurst is set, else one turn per message in order.
func runWorkerExecDispatches(tc workerTestCase, pool *WorkerPool, msgs []db.Message) {
	ctx := context.Background()
	if tc.enqueueAsBurst {
		ids := make([]string, len(msgs))
		for i, m := range msgs {
			ids[i] = m.ID
		}
		runLiveBurst(ctx, pool, msgs[0].ThreadID, "turn-"+msgs[0].ID, ids...)
		return
	}
	for _, m := range msgs {
		runLiveBurst(ctx, pool, m.ThreadID, "turn-"+m.ID, m.ID)
	}
}

func assertWorkerDeliveries(t *testing.T, tc workerTestCase, runnerCalls int, passedSessions, deliveredTexts, deliveredChannels []string, deliveredAttachments []*delivery.Attachment, wantDeliveredExcludes []string) {
	t.Helper()
	if tc.checkRunnerCalls {
		assert.Equal(t, tc.wantRunnerCalls, runnerCalls, "runnerCalls")
	}
	if len(tc.wantPassedSessions) > 0 {
		assert.Equal(t, tc.wantPassedSessions, passedSessions, "passedSessions")
	}
	if tc.checkDeliveryCalls {
		assert.Len(t, deliveredTexts, tc.wantDeliveryCalls, "deliveryCalls")
	}
	if len(tc.wantDeliveredTexts) > 0 {
		assert.Equal(t, tc.wantDeliveredTexts, deliveredTexts, "deliveredTexts")
	}
	joinedDelivered := strings.Join(deliveredTexts, "\n")
	assertContainsAll(t, joinedDelivered, tc.wantDeliveredSubstrings, "delivered text")
	assertExcludesAll(t, joinedDelivered, wantDeliveredExcludes, "delivered text")

	if len(tc.wantAttachments) > 0 {
		require.Len(t, deliveredAttachments, len(tc.wantAttachments), "attachments len")
		for i, wantAtt := range tc.wantAttachments {
			assert.Equal(t, wantAtt.Filename, deliveredAttachments[i].Filename, "attachment[%d] filename", i)
		}
	}
	for _, wantCh := range tc.wantDeliveredChannels {
		assert.Contains(t, deliveredChannels, wantCh, "expected delivery to channel")
	}
}

func assertWorkerSavedMessages(t *testing.T, tc workerTestCase, store db.Store, msgs []db.Message) {
	t.Helper()
	for _, m := range msgs {
		dbMsg, err := getMessage(store, m.ID)
		require.NoError(t, err, "get message %s", m.ID)
		require.NotNil(t, dbMsg, "get message %s", m.ID)
		if tc.wantStatus != "" {
			assert.Equal(t, tc.wantStatus, dbMsg.Status, "message %s status", m.ID)
		}
		if tc.wantRetryCount > 0 {
			assert.Equal(t, tc.wantRetryCount, dbMsg.RetryCount, "message %s retryCount", m.ID)
		}
		if tc.wantErrorContains != "" {
			assert.Contains(t, dbMsg.ErrorMessage, tc.wantErrorContains, "message %s error", m.ID)
		}
		if tc.wantDBContent != "" {
			assert.Equal(t, tc.wantDBContent, dbMsg.Content, "message %s content", m.ID)
		}
		if tc.wantResponseText != "" {
			assert.Equal(t, tc.wantResponseText, dbMsg.ResponseText, "message %s response", m.ID)
		}
	}
}

func assertWorkerPromptsAndState(t *testing.T, tc workerTestCase, store db.Store, threadID, capturedPrompt string, promptsSeen []string, msgs []db.Message) {
	t.Helper()
	assertContainsAll(t, capturedPrompt, tc.wantPromptContains, "prompt")
	assertExcludesAll(t, capturedPrompt, tc.wantPromptExcludes, "prompt")

	for attemptIdx, subs := range tc.wantAttemptPromptContains {
		require.Less(t, attemptIdx, len(promptsSeen), "expected attempt %d prompt", attemptIdx)
		assertContainsAll(t, promptsSeen[attemptIdx], subs, fmt.Sprintf("attempt %d prompt", attemptIdx))
	}
	for attemptIdx, subs := range tc.wantAttemptPromptExcludes {
		require.Less(t, attemptIdx, len(promptsSeen), "expected attempt %d prompt", attemptIdx)
		assertExcludesAll(t, promptsSeen[attemptIdx], subs, fmt.Sprintf("attempt %d prompt", attemptIdx))
	}
	if tc.wantSavedSession != "" {
		s, err := getSessionID(store, threadID)
		require.NoError(t, err, "getSessionID")
		assert.Equal(t, tc.wantSavedSession, s, "savedSession")
	}
	if tc.checkTurnCount {
		c, err := getSessionTurnCount(store, threadID)
		require.NoError(t, err, "getSessionTurnCount")
		assert.Equal(t, tc.wantTurnCount, c, "turnCount")
	}
	assertWorkerSavedMessages(t, tc, store, msgs)
}

func makeWorkerTestConfig(tc workerTestCase, store db.Store, sessMgr *session.Manager, tmpHome string, steps []mockRunnerStep, maxAttempts int, mu *sync.Mutex, runnerCalls *int, passedSessions, promptsSeen *[]string, capturedPrompt *string, deliveredChannels, deliveredTexts *[]string, deliveredAttachments *[]*delivery.Attachment) WorkerPoolConfig {
	cfg := WorkerPoolConfig{
		Store: store, SessionManager: sessMgr,
		BackoffBase: 5 * time.Millisecond, MaxAttempts: maxAttempts,
		RunnerFunc: func(ctx context.Context, agyBin, prompt, sessionID, apiKey, model string, timeoutMinutes int) (string, string, int, error) {
			mu.Lock()
			idx := *runnerCalls
			*runnerCalls++
			*passedSessions = append(*passedSessions, sessionID)
			*promptsSeen = append(*promptsSeen, prompt)
			*capturedPrompt = prompt
			mu.Unlock()
			var step mockRunnerStep
			if len(steps) > 0 {
				if idx >= len(steps) {
					idx = len(steps) - 1
				}
				step = steps[idx]
			}
			return execMockRunnerStep(step, tmpHome, sessionID)
		},
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error {
			mu.Lock()
			*deliveredChannels = append(*deliveredChannels, channelID)
			*deliveredTexts = append(*deliveredTexts, text)
			mu.Unlock()
			return nil
		},
		TypingFunc: noopTyping,
	}
	if len(tc.wantAttachments) > 0 {
		cfg.DeliveryWithAttachmentsFunc = func(s *discordgo.Session, channelID, text string, attachments []*delivery.Attachment) error {
			mu.Lock()
			*deliveredChannels = append(*deliveredChannels, channelID)
			*deliveredTexts = append(*deliveredTexts, text)
			*deliveredAttachments = attachments
			mu.Unlock()
			return nil
		}
	}
	if tc.notifierReply != "" {
		cfg.NotifierFunc = func(agyBin, apiKey, desc string) string { return tc.notifierReply }
	}
	if tc.policyMode != "" {
		cfg.ResolveChannelPolicy = func(cID, cName string) config.ChannelPolicy { return config.ChannelPolicy{Mode: tc.policyMode} }
	}
	return cfg
}

func runWorkerTestCase(t *testing.T, tc workerTestCase) {
	t.Helper()
	store, sqlDB := newTestStore(t)
	tmpHome, sessMgr, threadID := initWorkerTestSession(t, tc, store, sqlDB)
	steps, wantDeliveredExcludes := setupWorkerTestPNG(t, tc, append([]mockRunnerStep(nil), tc.runnerSteps...), append([]string(nil), tc.wantDeliveredExcludes...))

	if tc.seedTurnCount > 0 && tc.seedIdleAge == 0 {
		for range tc.seedTurnCount {
			_, err := incrementSessionTurnCount(store, threadID)
			require.NoError(t, err, "incrementSessionTurnCount")
		}
	}

	maxAttempts := tc.maxAttempts
	if maxAttempts == 0 {
		maxAttempts = 1
	}

	var mu sync.Mutex
	var runnerCalls int
	var passedSessions, promptsSeen, deliveredTexts, deliveredChannels []string
	var capturedPrompt string
	var deliveredAttachments []*delivery.Attachment

	cfg := makeWorkerTestConfig(tc, store, sessMgr, tmpHome, steps, maxAttempts, &mu, &runnerCalls, &passedSessions, &promptsSeen, &capturedPrompt, &deliveredChannels, &deliveredTexts, &deliveredAttachments)
	cfg.AgentName = "aerial"

	pool := NewWorkerPool(cfg)

	msgs := make([]db.Message, len(tc.messages))
	for i, m := range tc.messages {
		if m.Status == "" {
			m.Status = db.StatusPending
		}
		if m.CreatedAt.IsZero() {
			m.CreatedAt = time.Now().UTC()
		}
		msgs[i] = m
		require.NoError(t, insertMessage(store, m), "insert message %s", m.ID)
	}

	runWorkerExecDispatches(tc, pool, msgs)

	mu.Lock()
	defer mu.Unlock()
	assertWorkerDeliveries(t, tc, runnerCalls, passedSessions, deliveredTexts, deliveredChannels, deliveredAttachments, wantDeliveredExcludes)
	assertWorkerPromptsAndState(t, tc, store, threadID, capturedPrompt, promptsSeen, msgs)
}

type burstTestCase struct {
	name, channelID, seedSessionID, botUserID, classifierJSON, runnerConvID, runnerResponse, wantSavedSession, wantFinalStatus, wantDeliveredText, wantPromptPrefix, wantClassifierPromptContains, wantAlertTitle, wantAlertChannel string
	messages                                                                                                                                                                                                                        []db.Message
	historyMessages                                                                                                                                                                                                                 []HistoryMessage
	runnerSteps                                                                                                                                                                                                                     []mockRunnerStep
	seedTranscripts                                                                                                                                                                                                                 []string
	channelInstructions                                                                                                                                                                                                             map[string]string
	policy                                                                                                                                                                                                                          config.ChannelPolicy
	cachedChannels                                                                                                                                                                                                                  []*discordgo.Channel
	wantMsgErrors, wantMsgResponses                                                                                                                                                                                                 map[string]string
	wantPromptContains, wantPromptExcludes, wantPassedSessions, wantAlertBodyContains                                                                                                                                               []string
	seedSession, checkClassifierCalls, checkDeliveryCalls, preserveSessionInRunner, sequentialBursts, checkSavedSession, enableHistoryFetcher, wantPassedInitialSession, wantSingleInstructionTagPerPrompt, wantNoStubDir           bool
	rotateBeforeTurn, seedTurnCount, maxAttempts, wantClassifierCalls, wantRunnerCalls, wantDeliveryCalls, wantTurnCount, wantMinTypingCalls, wantMaxTypingCalls                                                                    int
	checkMaxTypingCalls                                                                                                                                                                                                             bool
	wantTurnPromptContains, wantTurnPromptExcludes                                                                                                                                                                                  map[int][]string
}

func setupBurstChannelInstructions(t *testing.T, tmpDir string, instructions map[string]string) {
	t.Helper()
	if len(instructions) == 0 {
		return
	}
	channelsDir := filepath.Join(tmpDir, "channels")
	require.NoError(t, os.MkdirAll(channelsDir, 0o755), "MkdirAll")
	for fname, fileContent := range instructions {
		require.NoError(t, os.WriteFile(filepath.Join(channelsDir, fname), []byte(fileContent), 0o644), "WriteFile")
	}
	oldDirs := config.ChannelInstructionsDirs
	config.ChannelInstructionsDirs = []string{channelsDir}
	t.Cleanup(func() { config.ChannelInstructionsDirs = oldDirs })
}

func seedBurstTranscripts(t *testing.T, tmpDir string, transcripts []string) {
	t.Helper()
	for _, sessID := range transcripts {
		sessDir := filepath.Join(tmpDir, ".gemini", "antigravity-cli", "brain", sessID)
		require.NoError(t, os.MkdirAll(filepath.Join(sessDir, ".system_generated", "logs"), 0o755), "MkdirAll")
		require.NoError(t, os.WriteFile(filepath.Join(sessDir, ".system_generated", "logs", "transcript.jsonl"), []byte(`{"step_index":0}`+"\n"), 0o644), "WriteFile")
		past := time.Now().Add(-10 * time.Second)
		require.NoError(t, os.Chtimes(sessDir, past, past), "Chtimes")
	}
}

func setupBurstTestEnv(t *testing.T, tc burstTestCase, tmpDir string, store *db.SQLStore, sessMgr *session.Manager) string {
	t.Helper()
	setupBurstChannelInstructions(t, tmpDir, tc.channelInstructions)
	for _, ch := range tc.cachedChannels {
		CacheDiscordChannel(ch)
		chID := ch.ID
		t.Cleanup(func() { InvalidateChannelCache(chID) })
	}

	var initialSessionID string
	if tc.seedSession {
		initialSessionID = uuid.New().String()
		require.NoError(t, saveSessionID(store, tc.channelID, initialSessionID), "saveSessionID")
		_, err := ensureTestSessionDir(sessMgr, initialSessionID)
		require.NoError(t, err, "ensureTestSessionDir")
		cliPbDir := filepath.Join(tmpDir, ".gemini", "antigravity-cli", "conversations")
		require.NoError(t, os.MkdirAll(cliPbDir, 0o755), "MkdirAll")
		require.NoError(t, os.WriteFile(filepath.Join(cliPbDir, initialSessionID+".pb"), []byte("mock-pb"), 0o644), "WriteFile")
	}
	if tc.seedSessionID != "" {
		initialSessionID = tc.seedSessionID
		require.NoError(t, saveSessionID(store, tc.channelID, tc.seedSessionID), "saveSessionID")
	}
	seedBurstTranscripts(t, tmpDir, tc.seedTranscripts)
	for range tc.seedTurnCount {
		_, err := incrementSessionTurnCount(store, tc.channelID)
		require.NoError(t, err, "incrementSessionTurnCount")
	}
	return initialSessionID
}

func assertBurstAlertAndOutputs(t *testing.T, tc burstTestCase, alertTitle, alertChannel, alertBody string, classifierCalls, runnerCalls, deliveryCalls, typingCalls int, passedSessions []string, deliveredText, passedSessID, initialSessionID string) {
	t.Helper()
	if tc.wantAlertTitle != "" {
		assert.Equal(t, tc.wantAlertTitle, alertTitle, "alertTitle")
		if tc.wantAlertChannel != "" {
			assert.Equal(t, tc.wantAlertChannel, alertChannel, "alertChannel")
		}
		assertContainsAll(t, alertBody, tc.wantAlertBodyContains, "alertBody")
	}
	if tc.checkClassifierCalls {
		assert.Equal(t, tc.wantClassifierCalls, classifierCalls, "classifierCalls")
	}
	assert.Equal(t, tc.wantRunnerCalls, runnerCalls, "runnerCalls")
	if len(tc.wantPassedSessions) > 0 {
		assert.Equal(t, tc.wantPassedSessions, passedSessions, "passedSessions")
	}
	if tc.checkDeliveryCalls {
		assert.Equal(t, tc.wantDeliveryCalls, deliveryCalls, "deliveryCalls")
	}
	if tc.wantDeliveredText != "" {
		assert.Equal(t, tc.wantDeliveredText, deliveredText, "deliveredText")
	}
	if tc.wantMinTypingCalls > 0 {
		assert.GreaterOrEqual(t, typingCalls, tc.wantMinTypingCalls, "typingCalls")
	}
	if tc.checkMaxTypingCalls {
		assert.LessOrEqual(t, typingCalls, tc.wantMaxTypingCalls, "typingCalls")
	}
	if tc.wantPassedInitialSession {
		assert.Equal(t, initialSessionID, passedSessID, "passedSessID")
	}
}

func assertBurstPrompts(t *testing.T, tc burstTestCase, receivedPrompt, capturedClassifierPrompt string, capturedPrompts []string) {
	t.Helper()
	if tc.wantPromptPrefix != "" {
		assert.True(t, strings.HasPrefix(receivedPrompt, tc.wantPromptPrefix), "prompt prefix missing")
	}
	if tc.wantSingleInstructionTagPerPrompt {
		for i, p := range capturedPrompts {
			assert.Equal(t, 1, strings.Count(p, "<CHANNEL_INSTRUCTIONS>"), "attempt %d: <CHANNEL_INSTRUCTIONS>", i+1)
			assert.Equal(t, 1, strings.Count(p, "</CHANNEL_INSTRUCTIONS>"), "attempt %d: </CHANNEL_INSTRUCTIONS>", i+1)
		}
	}
	assertContainsAll(t, receivedPrompt, tc.wantPromptContains, "runner prompt")
	assertExcludesAll(t, receivedPrompt, tc.wantPromptExcludes, "runner prompt")

	for turnIdx, subs := range tc.wantTurnPromptContains {
		require.Less(t, turnIdx, len(capturedPrompts), "expected turn %d prompt", turnIdx)
		assertContainsAll(t, capturedPrompts[turnIdx], subs, fmt.Sprintf("turn %d prompt", turnIdx))
	}
	for turnIdx, subs := range tc.wantTurnPromptExcludes {
		require.Less(t, turnIdx, len(capturedPrompts), "expected turn %d prompt", turnIdx)
		assertExcludesAll(t, capturedPrompts[turnIdx], subs, fmt.Sprintf("turn %d prompt", turnIdx))
	}
	if tc.wantClassifierPromptContains != "" {
		assert.Contains(t, capturedClassifierPrompt, tc.wantClassifierPromptContains, "classifier prompt missing")
	}
}

func assertBurstState(t *testing.T, tc burstTestCase, store db.Store, tmpDir string, burst []db.Message) {
	t.Helper()
	if tc.checkSavedSession {
		s, err := getSessionID(store, tc.channelID)
		require.NoError(t, err, "getSessionID")
		assert.Equal(t, tc.wantSavedSession, s, "savedSession")
	}
	if tc.wantNoStubDir {
		for _, root := range []string{"/data/brain/" + tc.channelID, filepath.Join(tmpDir, ".gemini", "antigravity-cli", "brain", tc.channelID), filepath.Join(tmpDir, ".gemini", "antigravity", "brain", tc.channelID)} {
			assert.NoFileExists(t, root, "unexpected file at %s", root)
			assert.NoDirExists(t, root, "unexpected dir at %s", root)
		}
	}
	turnCount, err := getSessionTurnCount(store, tc.channelID)
	require.NoError(t, err, "getSessionTurnCount")
	assert.Equal(t, tc.wantTurnCount, turnCount, "turnCount")
	wantStatus := tc.wantFinalStatus
	if wantStatus == "" {
		wantStatus = db.StatusCompleted
	}
	for _, m := range burst {
		saved, err := getMessage(store, m.ID)
		require.NoError(t, err, "get message %s", m.ID)
		require.NotNil(t, saved, "get message %s", m.ID)
		assert.Equal(t, wantStatus, saved.Status, "message %s status", m.ID)
		if wantErr, ok := tc.wantMsgErrors[m.ID]; ok {
			assert.Contains(t, saved.ErrorMessage, wantErr, "message %s error", m.ID)
		}
		if wantResp, ok := tc.wantMsgResponses[m.ID]; ok {
			assert.Equal(t, wantResp, saved.ResponseText, "message %s response", m.ID)
		}
	}
}

func makeBurstTestConfig(tc burstTestCase, store db.Store, sessMgr *session.Manager, dg *discordgo.Session, cls *classifier.Classifier, tmpDir, initialSessionID string, mu *sync.Mutex, runnerCalls, deliveryCalls, typingCalls *int, receivedPrompt, deliveredText, passedSessID *string, capturedPrompts, passedSessions *[]string, alertChannel, alertTitle, alertBody *string, alertReceived chan struct{}) WorkerPoolConfig {
	cfg := WorkerPoolConfig{
		Store: store, SessionManager: sessMgr, DiscordSession: dg, BackoffBase: 5 * time.Millisecond,
		MaxAttempts: tc.maxAttempts, Classifier: cls,
		SystemAlertFunc: func(s *discordgo.Session, channelNameOrID, title, body string) error {
			mu.Lock()
			*alertChannel, *alertTitle, *alertBody = channelNameOrID, title, body
			mu.Unlock()
			select {
			case alertReceived <- struct{}{}:
			default:
			}
			return nil
		},
		RunnerFunc: func(ctx context.Context, agyBin, prompt, sessID, apiKey, model string, timeoutMinutes int) (string, string, int, error) {
			mu.Lock()
			idx := *runnerCalls
			*runnerCalls++
			*receivedPrompt = prompt
			*capturedPrompts = append(*capturedPrompts, prompt)
			*passedSessID = sessID
			*passedSessions = append(*passedSessions, sessID)
			mu.Unlock()
			if len(tc.runnerSteps) > 0 {
				if idx >= len(tc.runnerSteps) {
					idx = len(tc.runnerSteps) - 1
				}
				return execMockRunnerStep(tc.runnerSteps[idx], tmpDir, sessID)
			}
			convID := tc.runnerConvID
			if tc.preserveSessionInRunner && convID == "" {
				convID = initialSessionID
			}
			return mockJSONResponse(convID, tc.runnerResponse), "", 0, nil
		},
		DeliveryFunc: func(sess *discordgo.Session, channelID, text string) error {
			mu.Lock()
			*deliveryCalls++
			*deliveredText = text
			mu.Unlock()
			return nil
		},
		TypingFunc: func(sess *discordgo.Session, channelID string) func() {
			mu.Lock()
			*typingCalls++
			mu.Unlock()
			return func() {}
		},
		ResolveChannelPolicy: func(channelID, channelName string) config.ChannelPolicy { return tc.policy },
	}
	if tc.enableHistoryFetcher || len(tc.historyMessages) > 0 {
		cfg.HistoryFetcher = func(ctx context.Context, cID, beforeID string, limit int) ([]HistoryMessage, error) {
			return tc.historyMessages, nil
		}
	}
	return cfg
}

func runBurstTestCase(t *testing.T, tc burstTestCase) {
	t.Helper()
	store := testStore(t)
	tmpDir := t.TempDir()
	sessMgr := session.New(tmpDir, "")

	initialSessionID := setupBurstTestEnv(t, tc, tmpDir, store, sessMgr)

	var mu sync.Mutex
	var classifierCalls, runnerCalls, deliveryCalls, typingCalls int
	var deliveredText, receivedPrompt, passedSessID, capturedClassifierPrompt string
	var capturedPrompts, passedSessions []string
	var alertChannel, alertTitle, alertBody string
	alertReceived := make(chan struct{}, 1)

	var cls *classifier.Classifier
	if tc.classifierJSON != "" {
		cls = classifier.New(nil)
		cls.LLMFunc = func(ctx context.Context, model, prompt string) (string, error) {
			mu.Lock()
			classifierCalls++
			capturedClassifierPrompt = prompt
			mu.Unlock()
			return tc.classifierJSON, nil
		}
	}

	var dg *discordgo.Session
	if tc.botUserID != "" {
		dg = &discordgo.Session{State: discordgo.NewState()}
		dg.State.User = &discordgo.User{ID: tc.botUserID, Username: "Aerial"}
	}

	cfg := makeBurstTestConfig(tc, store, sessMgr, dg, cls, tmpDir, initialSessionID, &mu, &runnerCalls, &deliveryCalls, &typingCalls, &receivedPrompt, &deliveredText, &passedSessID, &capturedPrompts, &passedSessions, &alertChannel, &alertTitle, &alertBody, alertReceived)
	if cfg.AgentName == "" {
		cfg.AgentName = "aerial"
	}

	pool := NewWorkerPool(cfg)
	if tc.wantAlertTitle != "" {
		pool.Start()
		defer pool.Stop()
	}

	now := time.Now().UTC()
	burst := make([]db.Message, len(tc.messages))
	for i, m := range tc.messages {
		if m.ThreadID == "" {
			m.ThreadID = tc.channelID
		}
		if m.Status == "" {
			m.Status = db.StatusPending
		}
		if m.CreatedAt.IsZero() {
			m.CreatedAt = now.Add(time.Duration(i*2) * time.Second)
		}
		burst[i] = m
	}

	for i, m := range burst {
		if tc.sequentialBursts && tc.rotateBeforeTurn > 0 && i+1 == tc.rotateBeforeTurn {
			require.NoError(t, store.RotateSessionID(context.Background(), tc.channelID, ""), "RotateSessionID")
		}
		require.NoError(t, insertMessage(store, m), "insertMessage")
		if tc.sequentialBursts {
			runLiveBurst(context.Background(), pool, m.ThreadID, "turn-"+m.ID, m.ID)
		}
	}
	if !tc.sequentialBursts {
		ids := make([]string, len(burst))
		for i, m := range burst {
			ids[i] = m.ID
		}
		runLiveBurst(context.Background(), pool, burst[0].ThreadID, "turn-"+burst[0].ID, ids...)
	}

	if tc.wantAlertTitle != "" {
		select {
		case <-alertReceived:
		case <-time.After(2 * time.Second):
			require.FailNow(t, "timed out waiting for system alert")
		}
	}

	mu.Lock()
	defer mu.Unlock()
	assertBurstAlertAndOutputs(t, tc, alertTitle, alertChannel, alertBody, classifierCalls, runnerCalls, deliveryCalls, typingCalls, passedSessions, deliveredText, passedSessID, initialSessionID)
	assertBurstPrompts(t, tc, receivedPrompt, capturedClassifierPrompt, capturedPrompts)
	assertBurstState(t, tc, store, tmpDir, burst)
}

func TestWorkerPool_PreviousSessionFallback(t *testing.T) {
	t.Parallel()
	prev, err := getPreviousSessionID(nil, "")
	assert.NoError(t, err, "expected no error for nil store")
	assert.Empty(t, prev, "expected empty previous session for nil store")
}

// newScriptedDaemonSpawner returns a mockDaemonSpawner that responds with pre-scripted events.
func newScriptedDaemonSpawner(conversationID string, turnResponses ...string) *mockDaemonSpawner {
	return &mockDaemonSpawner{
		SpawnFn: func(ctx context.Context, cfg runner.DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error) {
			inR, inW := io.Pipe()
			outR, outW := io.Pipe()
			_, errW := io.Pipe()
			_ = errW.Close()
			convID := conversationID
			if convID == "" {
				convID = cfg.SessionID
			}
			if convID == "" {
				convID = uuid.New().String()
			}
			go func() {
				defer outW.Close()
				if _, err := fmt.Fprintf(outW, "{\"event\":\"init\",\"conversation_id\":%q}\n", convID); err != nil {
					return
				}
				scanner := bufio.NewScanner(inR)
				for idx := 0; scanner.Scan(); idx++ {
					if idx < len(turnResponses) {
						_, _ = outW.Write([]byte(turnResponses[idx]))
					} else {
						_, _ = outW.Write([]byte("{\"event\":\"result\",\"result\":{\"status\":\"SUCCESS\",\"response\":\"ok\",\"usage\":{\"total_tokens\":5}}}\n"))
					}
				}
			}()
			return inW, outR, io.NopCloser(bytes.NewReader(nil)), newMockProcessHandle(12345), nil
		},
	}
}

type errQueueStore struct{ db.Store }

func (*errQueueStore) UpdateMessageStatus(context.Context, string, string, string, ...db.TurnTelemetry) error {
	return errors.New("errQueueStore: update message status error")
}

func (*errQueueStore) UpdateMessageCompleted(context.Context, string, string, string, ...db.TurnTelemetry) error {
	return errors.New("errQueueStore: update message completed error")
}

func (*errQueueStore) SaveSessionID(context.Context, string, string) error {
	return errors.New("errQueueStore: save session id error")
}

func (*errQueueStore) RotateSessionID(context.Context, string, string) error {
	return errors.New("errQueueStore: rotate session id error")
}

type mockClaimStore struct {
	db.Store

	claimErr         error
	claimed          bool
	claimDispatchErr error
	claimedDispatch  bool
}

func (m *mockClaimStore) ClaimPendingMessage(context.Context, string, ...string) (bool, error) {
	return m.claimed, m.claimErr
}

func (m *mockClaimStore) ClaimPendingDispatch(context.Context, string, ...string) (bool, error) {
	return m.claimedDispatch, m.claimDispatchErr
}

func NewWorkerPool(cfg WorkerPoolConfig) *WorkerPool {
	return New(nil, cfg)
}

func newTestConfig(mutators ...func(*config.ConfigData)) *config.Config {
	data := config.DefaultConfigData()
	for _, m := range mutators {
		if m != nil {
			m(data)
		}
	}
	return config.NewFromData(data)
}

func ensureTestSessionDir(mgr *session.Manager, sessionID string) (string, error) {
	roots := mgr.Roots()
	if len(roots) == 0 {
		return "", errors.New("no session roots")
	}
	dir := filepath.Join(roots[0], sessionID)
	logsDir := filepath.Join(dir, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		return "", err
	}
	for _, name := range []string{"transcript.jsonl", "transcript_full.jsonl"} {
		p := filepath.Join(logsDir, name)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			if err := os.WriteFile(p, nil, 0o600); err != nil {
				return "", err
			}
		}
	}
	return dir, nil
}

type mockProcessHandle struct {
	pid     int
	mu      sync.Mutex
	killErr error
}

func newMockProcessHandle(pid int) *mockProcessHandle {
	return &mockProcessHandle{pid: pid}
}

func (m *mockProcessHandle) SetKillErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.killErr = err
}

func (m *mockProcessHandle) Pid() int { return m.pid }

func (m *mockProcessHandle) Kill() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.killErr
}

func (*mockProcessHandle) Wait() error { return nil }

func spawnDefaultQueueMockPipes(cfg runner.DaemonConfig, closeOutW bool) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	go func() {
		sessID := cfg.SessionID
		if sessID == "" || !runner.IsValidUUID(sessID) {
			sessID = "550e8400-e29b-41d4-a716-446655440000"
		}
		if _, err := fmt.Fprintf(outW, "{\"event\":\"init\",\"conversation_id\":%q}\n", sessID); err != nil {
			return
		}
		_ = errW.Close()
		if closeOutW {
			var buf [4096]byte
			if _, err := inR.Read(buf[:]); err == nil {
				go func() {
					if _, err := io.Copy(io.Discard, inR); err != nil {
						return
					}
				}()
			}
			_ = outW.Close()
			return
		}
		if _, err := io.Copy(io.Discard, inR); err != nil {
			return
		}
	}()
	return inW, outR, errR, newMockProcessHandle(12345), nil
}

type mockDaemonSpawner struct {
	SpawnFn func(ctx context.Context, cfg runner.DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error)
}

func newMockDaemonSpawner() *mockDaemonSpawner { return &mockDaemonSpawner{} }

func (m *mockDaemonSpawner) Spawn(ctx context.Context, cfg runner.DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error) {
	if m != nil && m.SpawnFn != nil {
		return m.SpawnFn(ctx, cfg)
	}
	return spawnDefaultQueueMockPipes(cfg, false)
}

type mockSpawner struct {
	mu           sync.Mutex
	lastSpawnCfg runner.DaemonConfig
}

func newMockSpawner() *mockSpawner { return &mockSpawner{} }

func (m *mockSpawner) Spawn(ctx context.Context, cfg runner.DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error) {
	m.mu.Lock()
	m.lastSpawnCfg = cfg
	m.mu.Unlock()
	return spawnDefaultQueueMockPipes(cfg, true)
}

func (m *mockSpawner) LastSpawnCfg() runner.DaemonConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastSpawnCfg
}
