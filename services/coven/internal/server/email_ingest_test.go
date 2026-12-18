package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/restatetest"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

type stubEmailClient struct {
	sentHeaders    []EmailMessageHeader
	inboxHeaders   []EmailMessageHeader
	searchErr      error
	inboxSearchErr error
	threads        map[string]*EmailThread
	threadErrs     map[string]error
	searchCalls    atomic.Int32
	threadCalls    atomic.Int32
	closed         atomic.Bool
}

func (s *stubEmailClient) SearchMessages(_ context.Context, _, query string, _ int, _ string) ([]EmailMessageHeader, string, error) {
	s.searchCalls.Add(1)
	if s.searchErr != nil {
		return nil, "", s.searchErr
	}
	if strings.Contains(query, "in:sent") && !strings.Contains(query, "-in:sent") {
		return s.sentHeaders, "", nil
	}
	if s.inboxSearchErr != nil {
		return nil, "", s.inboxSearchErr
	}
	return s.inboxHeaders, "", nil
}

func (s *stubEmailClient) GetThreadContent(_ context.Context, _, threadID string) (*EmailThread, error) {
	s.threadCalls.Add(1)
	if s.threadErrs != nil {
		if err, ok := s.threadErrs[threadID]; ok {
			return nil, err
		}
	}
	if s.threads != nil {
		if th, ok := s.threads[threadID]; ok {
			return th, nil
		}
	}
	return nil, errors.New("thread not found")
}

func (s *stubEmailClient) Close() error {
	s.closed.Store(true)
	return nil
}

func TestReloadableEmailConfig_HotReloadAndLKGC(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "coven.yaml")

	initial := config.EmailIngestionConfig{
		Enabled:   false,
		MCPURL:    "http://google-mcp.aerial/mcp",
		UserEmail: "user@example.com",
	}
	reloader := newReloadableEmailConfig(cfgPath, initial, os.ReadFile, nil)

	// File missing: keeps initial LKGC with defaults applied.
	got := reloader.Reload()
	assert.False(t, got.Enabled)
	assert.Equal(t, "http://google-mcp.aerial/mcp", got.MCPURL)
	assert.Equal(t, defaultEmailLookbackDays, got.LookbackDays)

	// Valid YAML update enables ingestion.
	validYAML := `
email_ingestion:
  enabled: true
  mcp_url: "http://google-mcp.aerial/mcp"
  user_email: "updated@example.com"
  lookback_days: 10
  max_threads_per_run: 15
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(validYAML), 0o600))
	got = reloader.Reload()
	assert.True(t, got.Enabled)
	assert.Equal(t, "updated@example.com", got.UserEmail)
	assert.Equal(t, 10, got.LookbackDays)
	assert.Equal(t, 15, got.MaxThreadsPerRun)

	// Broken YAML: retains LKGC.
	require.NoError(t, os.WriteFile(cfgPath, []byte("email_ingestion: [broken"), 0o600))
	got = reloader.Reload()
	assert.True(t, got.Enabled)
	assert.Equal(t, "updated@example.com", got.UserEmail)

	// Invalid enabled-without-user_email: retains LKGC.
	invalidYAML := `
email_ingestion:
  enabled: true
  mcp_url: "http://google-mcp.aerial/mcp"
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(invalidYAML), 0o600))
	got = reloader.Reload()
	assert.True(t, got.Enabled)
	assert.Equal(t, "updated@example.com", got.UserEmail)
}

func TestEmailPrompts_SecurityAndCCBlast(t *testing.T) {
	t.Parallel()

	fenced := "[BEGIN UNTRUSTED EMAIL CONTENT]\nHello\n[END UNTRUSTED EMAIL CONTENT]"

	normalSent := EmailExtractionPrompt(fenced, 2, 5)
	assert.Contains(t, normalSent, "[BEGIN UNTRUSTED EMAIL CONTENT]")
	assert.Contains(t, normalSent, "OTPs")
	assert.NotContains(t, normalSent, "CC-BLAST RULE")
	sentStart := strings.Index(normalSent, "{")
	sentEnd := strings.Index(normalSent, "\nIf nothing durable")
	require.Greater(t, sentStart, 0)
	require.Greater(t, sentEnd, sentStart)
	sentSchema, err := parseFactsJSON(normalSent[sentStart:sentEnd])
	require.NoError(t, err)
	require.Len(t, sentSchema.Facts, 1)
	assert.NotEmpty(t, sentSchema.Facts[0].FactText)
	require.Len(t, sentSchema.EntityUpdates, 1)
	assert.NotEmpty(t, sentSchema.EntityUpdates[0].Edges)

	ccBlastSent := EmailExtractionPrompt(fenced, 12, 5)
	assert.Contains(t, ccBlastSent, "CC-BLAST RULE")
	assert.Contains(t, ccBlastSent, "12 recipients")

	inboundMatched := InboundEmailFactPrompt(fenced, []store.MatchedEntity{
		{CanonicalName: "Acme Corp", Kind: "organization"},
	})
	assert.Contains(t, inboundMatched, "Acme Corp")
	assert.Contains(t, inboundMatched, "Do NOT invent or create new entities")
	inStart := strings.Index(inboundMatched, "{")
	inEnd := strings.Index(inboundMatched, "\nIf nothing durable")
	require.Greater(t, inStart, 0)
	require.Greater(t, inEnd, inStart)
	inSchema, err := parseFactsJSON(inboundMatched[inStart:inEnd])
	require.NoError(t, err)
	require.Len(t, inSchema.Facts, 1)
	assert.NotEmpty(t, inSchema.Facts[0].FactText)
	require.Len(t, inSchema.EntityUpdates, 1)
	assert.Empty(t, inSchema.EntityUpdates[0].Aliases)
	assert.Empty(t, inSchema.EntityUpdates[0].Edges)
	assert.Empty(t, inSchema.EntityUpdates[0].Summary)

	inboundEmpty := InboundEmailFactPrompt(fenced, nil)
	assert.Contains(t, inboundEmpty, "No known entities matched")
}

func TestFetchAndExtractEmailThread_SkipsExcludedSentDomain(t *testing.T) {
	t.Parallel()

	s := store.NewSQLStore(newTestDB(t))
	client := &stubEmailClient{
		threads: map[string]*EmailThread{
			"th-frame": {
				ThreadID: "th-frame",
				Subject:  "New photo",
				Messages: []EmailThreadMessage{
					{From: "user@example.com", To: "album@frames.example.com", Body: "Attached photo"},
				},
			},
		},
	}
	llmCalled := false
	llm := func(_ context.Context, _ string) (string, error) {
		llmCalled = true
		return `{"facts":[]}`, nil
	}
	res, err := fetchAndExtractEmailThread(
		t.Context(),
		client,
		s,
		llm,
		config.EmailIngestionConfig{
			Enabled:             true,
			UserEmail:           "user@example.com",
			ExcludedSentDomains: []string{"frames.example.com"},
		},
		"aerial",
		0,
		EmailCandidate{ThreadID: "th-frame", LatestMessageID: "m1", IsSent: true},
	)
	require.NoError(t, err)
	assert.True(t, res.Skipped)
	assert.False(t, llmCalled)
}

func TestCovenDreamer_EmailIngestion_SentAndInboundAndKindPreservation(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)
	sqlStore := store.NewSQLStore(db)
	emb := testEmbeddingAt(1, 1)

	// Pre-seed a non-person entity so we can verify inbound-only enrichment preserves its kind.
	require.NoError(t, sqlStore.UpsertEntityGraph(t.Context(), store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Acme Corp", Kind: "organization", Summary: "Cloud vendor"},
		},
	}))

	now := time.Now().UTC()
	emailClient := &stubEmailClient{
		sentHeaders: []EmailMessageHeader{
			{MessageID: "m-sent-1", ThreadID: "th-sent", From: "user@example.com", Date: now},
		},
		inboxHeaders: []EmailMessageHeader{
			{MessageID: "m-in-1", ThreadID: "th-inbound", From: "billing@acme.example", Date: now.Add(-time.Hour)},
			{MessageID: "m-spam-1", ThreadID: "th-spam", From: "noreply@alerts.example", Date: now.Add(-2 * time.Hour)},
		},
		threads: map[string]*EmailThread{
			"th-sent": {
				ThreadID: "th-sent",
				Subject:  "Project kickoff",
				Messages: []EmailThreadMessage{
					{From: "user@example.com", To: "jordan@example.com", Body: "Great working with Jordan on the Atlas launch."},
				},
			},
			"th-inbound": {
				ThreadID: "th-inbound",
				Subject:  "Acme Corp renewal",
				Messages: []EmailThreadMessage{
					{From: "billing@acme.example", To: "user@example.com", Body: "Acme Corp renewed the annual enterprise plan."},
				},
			},
			"th-spam": {
				ThreadID: "th-spam",
				Subject:  "Automated alert",
				Messages: []EmailThreadMessage{
					{From: "noreply@alerts.example", To: "user@example.com", Body: "Your OTP is 123456."},
				},
			},
		},
	}

	var llmKeys []string
	worker := NewWorker(WorkerConfig{
		Store:       sqlStore,
		Ollama:      &MockOllamaClient{embedding: emb},
		EmailClient: emailClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:          true,
			MCPURL:           "http://google-mcp.aerial/mcp",
			UserEmail:        "user@example.com",
			LookbackDays:     7,
			MaxThreadsPerRun: 10,
		},
		LLMClient: func(ctx context.Context, _ string) (string, error) {
			key := eriwire.LLMKeyFrom(ctx)
			llmKeys = append(llmKeys, key)
			if strings.Contains(key, "th-sent") {
				// Return 6 facts to verify capping at 5, plus forbidden fields to verify they are ignored.
				return `{
					"facts": [
						{"action":"ADD","fact_text":"User is collaborating with Jordan on Atlas launch","confidence":0.95,"durability":"high","specificity":"high"},
						{"action":"ADD","fact_text":"Fact 2 about Atlas","confidence":0.95,"durability":"high","specificity":"high"},
						{"action":"ADD","fact_text":"Fact 3 about Atlas","confidence":0.95,"durability":"high","specificity":"high"},
						{"action":"ADD","fact_text":"Fact 4 about Atlas","confidence":0.95,"durability":"high","specificity":"high"},
						{"action":"ADD","fact_text":"Fact 5 about Atlas","confidence":0.95,"durability":"high","specificity":"high"},
						{"action":"ADD","fact_text":"Fact 6 should be dropped by cap","confidence":0.95,"durability":"high","specificity":"high"}
					],
					"entity_updates": [
						{"canonical_name":"Jordan","kind":"person","summary":"Atlas collaborator","facts":["Works on Atlas launch"]}
					],
					"reinforced_ids": [999],
					"proactive_preferences": [{"scope":"global","rule_text":"Should be ignored"}],
					"procedural_candidates": [{"domain":"email","trigger":"ignored","steps":["a"]}]
				}`, nil
			}
			if strings.Contains(key, "th-inbound") {
				return `{
					"facts": [
						{"action":"ADD","fact_text":"Acme Corp renewed the annual enterprise plan","confidence":0.95,"durability":"high","specificity":"high"}
					],
					"entity_updates": [
						{"canonical_name":"Acme Corp","kind":"person","facts":["Renewed annual enterprise plan"]},
						{"canonical_name":"Unknown Recruiter","kind":"person","facts":["Should never be created"]}
					]
				}`, nil
			}
			return `{"facts":[]}`, nil
		},
	})
	dreamer := NewCovenDreamer(worker)

	h := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(h.ObjCtx, DreamRequest{IngestEmails: true}))

	// Spam thread was filtered before LLM; only sent + inbound called LLM.
	assert.Len(t, llmKeys, 2)
	assert.Contains(t, llmKeys[0], "coven:email:aerial:th-sent:m-sent-1")
	assert.Contains(t, llmKeys[1], "coven:email:aerial:th-inbound:m-in-1")

	// Sent thread created Jordan; inbound thread enriched Acme Corp (preserving kind=organization)
	// and did NOT create Unknown Recruiter.
	matchedJordan, err := sqlStore.MatchEntitiesInText(t.Context(), "Jordan")
	require.NoError(t, err)
	require.Len(t, matchedJordan, 1)
	assert.Equal(t, "person", matchedJordan[0].Kind)

	matchedAcme, err := sqlStore.MatchEntitiesInText(t.Context(), "Acme Corp")
	require.NoError(t, err)
	require.Len(t, matchedAcme, 1)
	assert.Equal(t, "organization", matchedAcme[0].Kind)

	matchedRecruiter, err := sqlStore.MatchEntitiesInText(t.Context(), "Unknown Recruiter")
	require.NoError(t, err)
	assert.Empty(t, matchedRecruiter)

	// All 3 threads are watermarked in Restate K/V state.
	rawState, ok := h.State(emailIngestedThreadsStateKey)
	require.True(t, ok)
	watermarks, ok := rawState.(map[string]emailIngestedEntry)
	require.True(t, ok)
	assert.Equal(t, "m-sent-1", watermarks["th-sent"].LastMessageID)
	assert.Equal(t, "m-in-1", watermarks["th-inbound"].LastMessageID)
	assert.Equal(t, "m-spam-1", watermarks["th-spam"].LastMessageID)
}

func TestCovenDreamer_EmailIngestion_LegacyRequestSkipsEmail(t *testing.T) {
	t.Parallel()

	emailClient := &stubEmailClient{}
	worker := NewWorker(WorkerConfig{
		EmailClient: emailClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
	})
	dreamer := NewCovenDreamer(worker)

	h := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(h.ObjCtx, DreamRequest{IngestEmails: false}))
	assert.Equal(t, int32(0), emailClient.searchCalls.Load())
}

func TestCovenDreamer_EmailIngestion_MidBatchRateLimitDefersCleanly(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)
	sqlStore := store.NewSQLStore(db)
	emb := testEmbeddingAt(1, 1)

	now := time.Now().UTC()
	emailClient := &stubEmailClient{
		sentHeaders: []EmailMessageHeader{
			{MessageID: "m1", ThreadID: "th-1", From: "user@example.com", Date: now},
			{MessageID: "m2", ThreadID: "th-2", From: "user@example.com", Date: now.Add(-time.Minute)},
		},
		threads: map[string]*EmailThread{
			"th-1": {ThreadID: "th-1", Messages: []EmailThreadMessage{{From: "user@example.com", Body: "First thread"}}},
			"th-2": {ThreadID: "th-2", Messages: []EmailThreadMessage{{From: "user@example.com", Body: "Second thread"}}},
		},
	}

	worker := NewWorker(WorkerConfig{
		Store:       sqlStore,
		Ollama:      &MockOllamaClient{embedding: emb},
		EmailClient: emailClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
		LLMClient: func(ctx context.Context, _ string) (string, error) {
			if strings.Contains(eriwire.LLMKeyFrom(ctx), "th-2") {
				return "", fmt.Errorf("quota: %w", eriwire.ErrRateLimited)
			}
			return `{"facts":[]}`, nil
		},
	})
	dreamer := NewCovenDreamer(worker)

	h := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(h.ObjCtx, DreamRequest{IngestEmails: true}))

	// Thread 1 was watermarked, thread 2 was not (so it retries next cycle), and EmailRLAttempt incremented.
	rawWM, ok := h.State(emailIngestedThreadsStateKey)
	require.True(t, ok)
	watermarks, ok := rawWM.(map[string]emailIngestedEntry)
	require.True(t, ok)
	assert.Contains(t, watermarks, "th-1")
	assert.NotContains(t, watermarks, "th-2")

	rawAttempt, ok := h.State(dreamAttemptStateKey)
	require.True(t, ok)
	assert.Equal(t, dreamAttemptState{EmailRLAttempt: 1}, rawAttempt)
}

func TestCovenDreamer_EmailIngestion_NonTransientSearchErrorIsolated(t *testing.T) {
	t.Parallel()

	emailClient := &stubEmailClient{
		searchErr: errors.New("oauth token expired"),
	}
	worker := NewWorker(WorkerConfig{
		EmailClient: emailClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
	})
	dreamer := NewCovenDreamer(worker)

	h := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(h.ObjCtx, DreamRequest{IngestEmails: true}))
	assert.Equal(t, int32(1), emailClient.searchCalls.Load())
}

func TestCovenDreamer_EmailIngestion_WatermarkPruning(t *testing.T) {
	t.Parallel()

	nowUnix := time.Now().Unix()
	initial := map[string]emailIngestedEntry{
		"old-thread": {LastMessageID: "m-old", IngestedAtUnix: nowUnix - (15 * 24 * 3600)},
		"new-thread": {LastMessageID: "m-new", IngestedAtUnix: nowUnix - (2 * 24 * 3600)},
	}

	emailClient := &stubEmailClient{}
	worker := NewWorker(WorkerConfig{
		EmailClient: emailClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
	})
	dreamer := NewCovenDreamer(worker)

	h := restatetest.NewObjectHarness(t, "aerial",
		restatetest.WithKeepTerminalOnly(),
		restatetest.WithInitialState(emailIngestedThreadsStateKey, initial),
	)
	require.NoError(t, dreamer.Dream(h.ObjCtx, DreamRequest{IngestEmails: true}))

	rawWM, ok := h.State(emailIngestedThreadsStateKey)
	require.True(t, ok)
	watermarks, ok := rawWM.(map[string]emailIngestedEntry)
	require.True(t, ok)
	assert.NotContains(t, watermarks, "old-thread")
	assert.Contains(t, watermarks, "new-thread")
}

func TestFetchAndExtractEmailThread_SkipsOnErrors(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	// Disabled and unconfigured search paths.
	res, err := fetchEmailCandidates(ctx, &stubEmailClient{}, config.EmailIngestionConfig{Enabled: false}, nil)
	require.NoError(t, err)
	assert.Equal(t, "disabled", res.SkippedReason)

	res, err = fetchEmailCandidates(ctx, nil, config.EmailIngestionConfig{Enabled: true, UserEmail: "user@example.com"}, nil)
	require.NoError(t, err)
	assert.Equal(t, "unconfigured", res.SkippedReason)

	// Inbox search error is isolated as non-fatal.
	inboxFailClient := &stubEmailClient{
		sentHeaders:    []EmailMessageHeader{{MessageID: "m1", ThreadID: "t1"}},
		inboxSearchErr: errors.New("inbox api 500"),
	}
	res, err = fetchEmailCandidates(ctx, inboxFailClient, config.EmailIngestionConfig{Enabled: true, UserEmail: "user@example.com"}, nil)
	require.NoError(t, err)
	assert.Equal(t, "inbox_search_error", res.SkippedReason)

	// Nil client/store/llm returns Failed (not watermarked).
	exRes, err := fetchAndExtractEmailThread(ctx, nil, nil, nil, config.EmailIngestionConfig{}, "aerial", 0, EmailCandidate{ThreadID: "t1"})
	require.NoError(t, err)
	assert.True(t, exRes.Failed)
	assert.False(t, exRes.Skipped)

	db := newTestDB(t)
	sqlStore := store.NewSQLStore(db)
	cfg := config.EmailIngestionConfig{Enabled: true, UserEmail: "user@example.com"}

	// Thread fetch error -> Failed (not watermarked).
	client := &stubEmailClient{
		threadErrs: map[string]error{"t-err": errors.New("mcp timeout")},
		threads: map[string]*EmailThread{
			"t-empty": {ThreadID: "t-empty"},
			"t-ok":    {ThreadID: "t-ok", Messages: []EmailThreadMessage{{From: "user@example.com", Body: "Hello"}}},
		},
	}
	noopLLM := func(_ context.Context, _ string) (string, error) { return `{"facts":[]}`, nil }
	exRes, err = fetchAndExtractEmailThread(ctx, client, sqlStore, noopLLM, cfg, "aerial", 0, EmailCandidate{ThreadID: "t-err", IsSent: true})
	require.NoError(t, err)
	assert.True(t, exRes.Failed)
	assert.False(t, exRes.Skipped)

	// Empty thread -> deliberate Skipped (watermarked).
	exRes, err = fetchAndExtractEmailThread(ctx, client, sqlStore, noopLLM, cfg, "aerial", 0, EmailCandidate{ThreadID: "t-empty", IsSent: true})
	require.NoError(t, err)
	assert.True(t, exRes.Skipped)
	assert.False(t, exRes.Failed)

	// Non-rate-limit LLM error -> Failed (not watermarked).
	errLLM := func(_ context.Context, _ string) (string, error) { return "", errors.New("bad gateway") }
	exRes, err = fetchAndExtractEmailThread(ctx, client, sqlStore, errLLM, cfg, "aerial", 0, EmailCandidate{ThreadID: "t-ok", IsSent: true})
	require.NoError(t, err)
	assert.True(t, exRes.Failed)
	assert.False(t, exRes.Skipped)

	// Invalid JSON from LLM -> Failed (not watermarked).
	badJSONLLM := func(_ context.Context, _ string) (string, error) { return "not json at all", nil }
	exRes, err = fetchAndExtractEmailThread(ctx, client, sqlStore, badJSONLLM, cfg, "aerial", 0, EmailCandidate{ThreadID: "t-ok", IsSent: true})
	require.NoError(t, err)
	assert.True(t, exRes.Failed)
	assert.False(t, exRes.Skipped)

	// Verify runEmailIngestion does NOT watermark a thread on transient failure.
	transientClient := &stubEmailClient{
		sentHeaders: []EmailMessageHeader{{MessageID: "m-fail", ThreadID: "t-err", From: "user@example.com", Date: time.Now().UTC()}},
		threadErrs:  map[string]error{"t-err": errors.New("temporary mcp error")},
	}
	transientWorker := NewWorker(WorkerConfig{
		Store:          sqlStore,
		EmailClient:    transientClient,
		EmailIngestion: cfg,
		LLMClient:      noopLLM,
	})
	h := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, NewCovenDreamer(transientWorker).Dream(h.ObjCtx, DreamRequest{IngestEmails: true}))
	if rawWM, ok := h.State(emailIngestedThreadsStateKey); ok {
		wm, ok := rawWM.(map[string]emailIngestedEntry)
		require.True(t, ok)
		assert.NotContains(t, wm, "t-err")
	}

	// Worker.Close closes the configured EmailClient and handles nil cleanly.
	var nilWorker *Worker
	require.NoError(t, nilWorker.Close())
	w := NewWorker(WorkerConfig{EmailClient: client})
	require.NoError(t, w.Close())
	assert.True(t, client.closed.Load())

	// setupCovenDependencies wires EmailClient when MCPURL is set.
	depWorker, depServer := setupCovenDependencies(&config.Config{
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
	}, db)
	require.NotNil(t, depServer)
	require.NotNil(t, depWorker.emailClient)
	require.NoError(t, depWorker.Close())
}
