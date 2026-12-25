package server

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/restatetest"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

func TestLoadDynamicHindsightConfig(t *testing.T) {
	t.Parallel()

	t.Run("merges postgres aliases, role defaults, and yaml overrides", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := store.NewSQLStore(db)
		require.NoError(t, s.UpsertEntityGraph(t.Context(), store.EntityGraphUpdate{
			Entities: []store.EntityUpsertInput{
				{CanonicalName: "Casey Taylor", Kind: "person", Aliases: []string{"100000000000000001", "casey_h", "override_me"}},
				{CanonicalName: "Aria", Kind: "agent", Aliases: []string{"aria_bot"}},
			},
		}))
		// DB contains "user" -> "DBUser" to confirm implicit role default wins over DB,
		// and YAML contains "override_me" -> "YAMLWinner" to confirm YAML wins over DB and defaults.
		var caseyID int64
		require.NoError(t, db.QueryRowContext(t.Context(), `SELECT id FROM entities WHERE canonical_name = 'Casey Taylor'`).Scan(&caseyID))
		execSQL(t, db, `INSERT INTO entity_aliases (entity_id, alias) VALUES ($1, 'user')`, caseyID)

		base := config.HindsightConfig{
			DefaultUserName: "Default Owner",
			AssistantName:   "Default Assistant",
			SpeakerAliases:  map[string]string{"  OVERRIDE_ME  ": "  YAMLWinner  "},
		}
		got := loadDynamicHindsightConfig(t.Context(), s, base)
		assert.Equal(t, map[string]string{
			"100000000000000001": "Casey Taylor",
			"casey_h":            "Casey Taylor",
			"aria_bot":           "Aria",
			"user":               "Default Owner",
			"assistant":          "Default Assistant",
			"override_me":        "YAMLWinner",
		}, got.SpeakerAliases)
	})

	t.Run("nil store and empty config yields nil map", func(t *testing.T) {
		t.Parallel()
		got := loadDynamicHindsightConfig(t.Context(), nil, config.HindsightConfig{})
		assert.Nil(t, got.SpeakerAliases)
	})

	t.Run("db error falls back to role defaults and yaml overrides", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := store.NewSQLStore(db)
		execSQL(t, db, `DROP TABLE entity_aliases`)
		got := loadDynamicHindsightConfig(t.Context(), s, config.HindsightConfig{
			DefaultUserName: "Owner",
			AssistantName:   "Atlas",
			SpeakerAliases:  map[string]string{"u-1": "Pat"},
		})
		assert.Equal(t, map[string]string{
			"user":      "Owner",
			"assistant": "Atlas",
			"u-1":       "Pat",
		}, got.SpeakerAliases)
	})
}

func TestMapHindsightEntityType(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		kind string
		want string
	}{
		{name: "person", kind: "person", want: "PERSON"},
		{name: "family uppercase", kind: "  FAMILY ", want: "PERSON"},
		{name: "doctor", kind: "doctor", want: "PERSON"},
		{name: "teacher", kind: "teacher", want: "PERSON"},
		{name: "org", kind: "org", want: "ORG"},
		{name: "place", kind: "place", want: "LOCATION"},
		{name: "agent", kind: "agent", want: "CONCEPT"},
		{name: "project", kind: "project", want: "CONCEPT"},
		{name: "unknown", kind: "device", want: ""},
		{name: "empty", kind: "", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, mapHindsightEntityType(tc.kind))
		})
	}
}

func TestEnrichHindsightRetainItems(t *testing.T) {
	t.Parallel()

	t.Run("nil store is a no-op", func(t *testing.T) {
		t.Parallel()
		items := []HindsightRetainItem{{Content: "hi", Context: "ctx", DocumentID: "d-1"}}
		assert.Equal(t, items, enrichHindsightRetainItems(t.Context(), nil, nil, items))
	})

	t.Run("populates deduplicated sorted entities and alias context", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := store.NewSQLStore(db)
		require.NoError(t, s.UpsertEntityGraph(t.Context(), store.EntityGraphUpdate{
			Entities: []store.EntityUpsertInput{
				{CanonicalName: "Jordan Taylor", Kind: "person", Aliases: []string{"jtown", "jordan@example.com"}},
				{CanonicalName: "Acme Corp", Kind: "org", Aliases: []string{"acme_hq"}},
				{CanonicalName: "Oakland", Kind: "place"},
				{CanonicalName: "Aerial", Kind: "agent"},
				{CanonicalName: "Toaster", Kind: "appliance"},
			},
		}))
		in := []HindsightRetainItem{
			{
				Content:    "Met jtown (jordan@example.com) at Oakland for acme_hq with Aerial and Toaster.",
				Context:    "Base context",
				DocumentID: "d-1",
				Entities:   []HindsightEntityInput{{Text: "jordan taylor", Type: "PERSON"}},
			},
			{
				Content:    "Check acme_hq status",
				Context:    "",
				DocumentID: "d-2",
			},
			{
				Content:    "   ",
				Context:    "Blank stays untouched",
				DocumentID: "d-3",
			},
		}
		got := enrichHindsightRetainItems(t.Context(), s, nil, in)
		require.Len(t, got, 3)
		// Original slice must not be mutated.
		assert.Equal(t, []HindsightEntityInput{{Text: "jordan taylor", Type: "PERSON"}}, in[0].Entities)
		assert.Equal(t, "Base context", in[0].Context)

		assert.Equal(t, []HindsightEntityInput{
			{Text: "Acme Corp", Type: "ORG"},
			{Text: "Aerial", Type: "CONCEPT"},
			{Text: "Oakland", Type: "LOCATION"},
			{Text: "Toaster"},
			{Text: "jordan taylor", Type: "PERSON"},
		}, got[0].Entities)
		assert.Equal(t, "Base context — aliases: acme_hq=Acme Corp, jordan@example.com=Jordan Taylor, jtown=Jordan Taylor", got[0].Context)

		assert.Equal(t, []HindsightEntityInput{{Text: "Acme Corp", Type: "ORG"}}, got[1].Entities)
		assert.Equal(t, "aliases: acme_hq=Acme Corp", got[1].Context)

		assert.Empty(t, got[2].Entities)
		assert.Equal(t, "Blank stays untouched", got[2].Context)
	})

	t.Run("caps alias context pairs at 20 sorted by alias", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := store.NewSQLStore(db)
		aliases := make([]string, 0, 25)
		tokens := make([]string, 0, 25)
		for i := range 25 {
			alias := "al_" + string(rune('a'+(i%26))) + string(rune('0'+(i/26)))
			aliases = append(aliases, alias)
			tokens = append(tokens, alias)
		}
		require.NoError(t, s.UpsertEntityGraph(t.Context(), store.EntityGraphUpdate{
			Entities: []store.EntityUpsertInput{
				{CanonicalName: "BigEntity", Kind: "org", Aliases: aliases},
			},
		}))
		got := enrichHindsightRetainItems(t.Context(), s, nil, []HindsightRetainItem{
			{Content: strings.Join(tokens, " "), DocumentID: "d-cap"},
		})
		require.Len(t, got, 1)
		prefix, ok := strings.CutPrefix(got[0].Context, "aliases: ")
		require.True(t, ok, "context=%q", got[0].Context)
		assert.Len(t, strings.Split(prefix, ", "), maxHindsightAliasContextPairs)
	})

	t.Run("yaml overrides win over db aliases and entities", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := store.NewSQLStore(db)
		require.NoError(t, s.UpsertEntityGraph(t.Context(), store.EntityGraphUpdate{
			Entities: []store.EntityUpsertInput{
				{CanonicalName: "DBAlice", Kind: "person", Aliases: []string{"casey_h", "alice_alt"}},
				{CanonicalName: "DBOther", Kind: "person", Aliases: []string{"same_alias"}},
				{CanonicalName: "Acme Corp", Kind: "org", Aliases: []string{"acme_hq"}},
			},
		}))
		overrides := map[string]string{
			"casey_h":    "YAMLBob",
			"same_alias": "same_alias",
		}
		got := enrichHindsightRetainItems(t.Context(), s, overrides, []HindsightRetainItem{
			{Content: "Ping casey_h and same_alias about acme_hq", Context: "ctx", DocumentID: "d-ovr-1"},
			{Content: "Ping casey_h and DBAlice", Context: "ctx", DocumentID: "d-ovr-2"},
			{Content: "Ping casey_h and alice_alt", Context: "ctx", DocumentID: "d-ovr-3"},
		})
		require.Len(t, got, 3)
		assert.Equal(t, []HindsightEntityInput{
			{Text: "Acme Corp", Type: "ORG"},
			{Text: "YAMLBob", Type: "PERSON"},
		}, got[0].Entities)
		assert.Equal(t, "ctx — aliases: acme_hq=Acme Corp, casey_h=YAMLBob", got[0].Context)

		assert.Equal(t, []HindsightEntityInput{
			{Text: "DBAlice", Type: "PERSON"},
			{Text: "YAMLBob", Type: "PERSON"},
		}, got[1].Entities)
		assert.Equal(t, "ctx — aliases: casey_h=YAMLBob", got[1].Context)

		assert.Equal(t, []HindsightEntityInput{
			{Text: "DBAlice", Type: "PERSON"},
			{Text: "YAMLBob", Type: "PERSON"},
		}, got[2].Entities)
		assert.Equal(t, "ctx — aliases: alice_alt=DBAlice, casey_h=YAMLBob", got[2].Context)
	})

	t.Run("db error fails open without altering item", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := store.NewSQLStore(db)
		require.NoError(t, s.UpsertEntityGraph(t.Context(), store.EntityGraphUpdate{
			Entities: []store.EntityUpsertInput{
				{CanonicalName: "Jordan Taylor", Kind: "person"},
			},
		}))
		execSQL(t, db, `DROP TABLE entity_aliases`)
		in := []HindsightRetainItem{{Content: "Ping Jordan Taylor", Context: "ctx", DocumentID: "d-err"}}
		got := enrichHindsightRetainItems(t.Context(), s, nil, in)
		assert.Equal(t, in, got)
	})
}

func TestHindsightThread_Extract_DynamicAliasesAndEnrichment(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	require.NoError(t, s.UpsertEntityGraph(t.Context(), store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Bravo", Kind: "agent", Aliases: []string{"bot-b"}},
			{CanonicalName: "Casey Taylor", Kind: "person", Aliases: []string{"casey_h"}},
		},
	}))
	now := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	execSQL(t, db, `INSERT INTO messages (id, row_id, agent, thread_id, channel_id, content, response_text, status, is_admin, created_at, updated_at)
VALUES ('dyn-1', 1, 'bot-b', 'th-dyn', 'ch-1', 'Ping casey_h about deploy', 'On it', 'COMPLETED', true, $1, $1)`, now)

	worker := NewWorker(WorkerConfig{
		Store: s,
		Stack: "aerial",
		Hindsight: config.HindsightConfig{
			Enabled:         true,
			URL:             "http://hindsight.test:8888",
			BankID:          "b1",
			DefaultUserName: "Owner",
			AssistantName:   "Atlas",
		},
	})
	h := restatetest.NewObjectHarness(t, "bot-b/th-dyn")
	require.NoError(t, NewHindsightThread(worker).Extract(h.ObjCtx, ExtractJobRequest{ThreadID: "th-dyn", Agent: "bot-b"}))
	require.Len(t, h.Sends(), 1)
	req, ok := h.Sends()[0].Input.(HindsightRetainRequest)
	require.True(t, ok)
	require.Len(t, req.Items, 1)
	assert.Contains(t, req.Items[0].Content, "Bravo: On it")
	assert.Contains(t, req.Items[0].Context, "identities: Owner (the user), Bravo (the assistant)")
	assert.Contains(t, req.Items[0].Context, "aliases: casey_h=Casey Taylor")
	assert.Equal(t, []HindsightEntityInput{
		{Text: "Bravo", Type: "CONCEPT"},
		{Text: "Casey Taylor", Type: "PERSON"},
	}, req.Items[0].Entities)
}

func TestHindsightIngest_DynamicAliasesAndEnrichment(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	require.NoError(t, s.UpsertEntityGraph(t.Context(), store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Jordan Taylor", Kind: "person", Aliases: []string{"jordan@example.com", "u-jordan"}},
		},
	}))
	seedConvMsgs(t, db, testConvMsg{
		id: "dyn-c1", rowID: 10, threadID: "th-dc", channelID: "ch-gen",
		authorID: "u-jordan", authorName: "j_alt", content: "Ping u-jordan tomorrow", age: time.Hour,
	})
	emailClient := &stubHindsightEmailClient{
		headers: []EmailMessageHeader{{ThreadID: "th-em", MessageID: "m-1", Date: time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)}},
		threads: map[string]*EmailThread{
			"th-em": {
				ThreadID: "th-em",
				Subject:  "Sync",
				Messages: []EmailThreadMessage{{From: "Old Name <jordan@example.com>", To: "owner@example.com", Body: "Coffee with u-jordan?"}},
			},
		},
	}
	calClient := &stubHindsightCalendarClient{
		events: []CalendarEvent{{
			ID: "ev-dyn", CalendarID: "primary", Summary: "Lunch",
			Start: "2026-12-23T12:00:00-08:00", End: "2026-12-23T13:00:00-08:00",
			Organizer: "owner@example.com",
			Attendees: []CalendarAttendee{{Email: "owner@example.com", Status: "accepted"}, {Email: "jordan@example.com", Status: "accepted"}},
		}},
	}
	hCfg := config.HindsightConfig{
		Enabled:         true,
		URL:             "http://hindsight.test:8888",
		BankID:          "aerial-personal",
		EmailEnabled:    true,
		CalendarEnabled: true,
	}
	worker := NewWorker(WorkerConfig{
		Store:          s,
		Stack:          "aerial",
		EmailClient:    emailClient,
		CalendarClient: calClient,
		Hindsight:      hCfg,
	})
	snap := hindsightIngestConfigSnapshot{
		Hindsight:     hCfg,
		Email:         config.EmailIngestionConfig{Enabled: true, UserEmail: "owner@example.com"},
		Calendar:      config.CalendarIngestionConfig{Enabled: true, UserEmail: "owner@example.com", CalendarIDs: []string{"primary"}, MaxAttendees: 6, MaxEventsPerRun: 10},
		Relationships: normalizeRelationshipConfig(config.RelationshipExtractionConfig{MaxThreadsPerRun: 10}),
		NowUnix:       time.Now().UTC().Unix(),
	}

	hEmail := restatetest.NewObjectHarness(t, "aerial")
	require.NoError(t, NewHindsightIngest(worker).runEmailIngest(hEmail.ObjCtx, snap))
	require.Len(t, hEmail.Sends(), 1)
	emReq, ok := hEmail.Sends()[0].Input.(HindsightRetainRequest)
	require.True(t, ok)
	assert.Contains(t, emReq.Items[0].Content, "From: Jordan Taylor\n")
	assert.Contains(t, emReq.Items[0].Context, "aliases: u-jordan=Jordan Taylor")
	assert.Equal(t, []HindsightEntityInput{{Text: "Jordan Taylor", Type: "PERSON"}}, emReq.Items[0].Entities)

	hCal := restatetest.NewObjectHarness(t, "aerial")
	require.NoError(t, NewHindsightIngest(worker).runCalendarIngest(hCal.ObjCtx, snap))
	require.Len(t, hCal.Sends(), 1)
	calReq, ok := hCal.Sends()[0].Input.(HindsightRetainRequest)
	require.True(t, ok)
	assert.Contains(t, calReq.Items[0].Content, "Attendees: Jordan Taylor")
	assert.Equal(t, []HindsightEntityInput{{Text: "Jordan Taylor", Type: "PERSON"}}, calReq.Items[0].Entities)

	hConv := restatetest.NewObjectHarness(t, "aerial", restatetest.WithInitialState(hindsightConversationWatermarkStateKey, int64(5)))
	require.NoError(t, NewHindsightIngest(worker).runConversationIngest(hConv.ObjCtx, "aerial", snap))
	require.Len(t, hConv.Sends(), 1)
	convReq, ok := hConv.Sends()[0].Input.(HindsightRetainRequest)
	require.True(t, ok)
	assert.Contains(t, convReq.Items[0].Content, "Jordan Taylor: Ping u-jordan tomorrow")
	assert.Contains(t, convReq.Items[0].Context, "aliases: u-jordan=Jordan Taylor")
	assert.Equal(t, []HindsightEntityInput{{Text: "Jordan Taylor", Type: "PERSON"}}, convReq.Items[0].Entities)
}
