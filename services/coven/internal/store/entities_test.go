package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestContainsWordBoundary(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		text string
		term string
		want bool
	}{
		{name: "ExactMatch", text: "al", term: "al", want: true},
		{name: "WordInSentence", text: "talk to al tomorrow", term: "al", want: true},
		{name: "PunctuationBoundary", text: "al's coffee shop", term: "al", want: true},
		{name: "SubstringPrefixRejected", text: "always check logs", term: "al", want: false},
		{name: "SubstringMiddleRejected", text: "balanced meals", term: "al", want: false},
		{name: "SubstringSuffixRejected", text: "local host", term: "al", want: false},
		{name: "ShortTermIgnored", text: "a b c", term: "a", want: false},
		{name: "EmptyText", text: "", term: "alice", want: false},
		{name: "MultiWordMatch", text: "met alice smith today", term: "alice smith", want: true},
		{name: "SecondOccurrenceMatches", text: "always ask al first", term: "al", want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, containsWordBoundary(tc.text, tc.term))
		})
	}
}

func TestSQLStore_EntityGraphAndMatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := NewSQLStore(db)

	factID, err := s.InsertFactWithProvenance(ctx, "Alice prefers matcha over coffee", angleEmbedding(0), "aerial", "thread-42", nil)
	require.NoError(t, err)

	update := EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{
				CanonicalName: "Alice",
				Kind:          "person",
				Summary:       "Platform engineering lead",
				Aliases:       []string{"Al", "A", "Ally", "link", "Home", "GO", "ac", "ok", "hi"},
			},
			{
				CanonicalName: "Bob",
				Kind:          "person",
				Summary:       "Infrastructure architect",
			},
		},
		Edges: []EntityEdgeUpsertInput{
			{SourceName: "Alice", TargetName: "Bob", Relation: "works_with", Notes: "core infra"},
		},
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alice", FactID: &factID, FactText: "Prefers matcha over coffee", SourceThreadID: "thread-42"},
			{EntityName: "Alice", FactText: "Lives in Oakland"},
			{EntityName: "Alice", FactText: "Runs marathons"},
			{EntityName: "Alice", FactText: "Uses Neovim"},
			{EntityName: "Alice", FactText: "Has a Shiba Inu"},
			{EntityName: "Alice", FactText: "Speaks Japanese"},
		},
	}
	require.NoError(t, s.UpsertEntityGraph(ctx, update))

	// Re-upserting same entity/edge/fact should be idempotent.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "alice", Summary: "Staff platform engineering lead", Aliases: []string{"al"}},
		},
		Edges: []EntityEdgeUpsertInput{
			{SourceName: "Alice", TargetName: "Bob", Relation: "WORKS_WITH", Notes: "updated notes"},
		},
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alice", FactID: &factID, FactText: "prefers matcha over coffee", SourceThreadID: "thread-42"},
		},
	}))

	tests := []struct {
		name      string
		text      string
		wantNames []string
	}{
		{name: "MatchesCanonicalName", text: "Can you ask Alice about the deploy?", wantNames: []string{"Alice"}},
		{name: "MatchesAliasWordBoundary", text: "Check in with Al, please.", wantNames: []string{"Alice"}},
		{name: "NoFalseSubstringHit", text: "We should always verify the build.", wantNames: []string{}},
		{name: "ShortAliasIgnored", text: "Pick a good restaurant.", wantNames: []string{}},
		{name: "BlockedCommonAliasesIgnored", text: "Check the link at home, go ok hi ac", wantNames: []string{}},
		{name: "MatchesMultipleEntities", text: "Ally and Bob are pairing today", wantNames: []string{"Bob", "Alice"}},
		{name: "EmptyText", text: "   ", wantNames: []string{}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			matched, err := s.MatchEntitiesInText(ctx, tc.text)
			require.NoError(t, err)
			gotNames := make([]string, len(matched))
			for i, m := range matched {
				gotNames[i] = m.CanonicalName
			}
			assert.Equal(t, tc.wantNames, gotNames)

			for _, m := range matched {
				if m.CanonicalName == "Alice" {
					assert.Equal(t, "Staff platform engineering lead", m.Summary)
					assert.Len(t, m.Edges, 1)
					assert.Equal(t, "updated notes", m.Edges[0].Notes)
					assert.Len(t, m.Facts, 6)
				}
			}
		})
	}
}

func TestSQLStore_QueryEntities(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := NewSQLStore(db)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{
				CanonicalName: "Alice",
				Kind:          "person",
				Summary:       "Platform engineering lead",
				Aliases:       []string{"Ally", "ChiefArchitect"},
			},
			{
				CanonicalName: "Bob",
				Kind:          "person",
				Summary:       "Infrastructure specialist",
			},
			{
				CanonicalName: "Oakland Lab",
				Kind:          "place",
				Summary:       "Hardware prototyping workshop",
				Aliases:       []string{"EastBayShop"},
			},
		},
		Edges: []EntityEdgeUpsertInput{
			{SourceName: "Alice", TargetName: "Bob", Relation: "works_with", Notes: "core infra"},
		},
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Prefers matcha"},
			{EntityName: "Alice", FactText: "Uses Neovim"},
			{EntityName: "Alice", FactText: "Lives in Oakland"},
			{EntityName: "Alice", FactText: "Runs marathons"},
			{EntityName: "Alice", FactText: "Has a Shiba Inu"},
			{EntityName: "Alice", FactText: "Speaks Japanese"},
		},
	}))

	tests := []struct {
		name      string
		filter    EntityQueryFilter
		wantNames []string
	}{
		{
			name:      "MatchesCanonicalNameCaseInsensitive",
			filter:    EntityQueryFilter{Query: "alic"},
			wantNames: []string{"Alice"},
		},
		{
			name:      "MatchesAliasCaseInsensitive",
			filter:    EntityQueryFilter{Query: "eastbay"},
			wantNames: []string{"Oakland Lab"},
		},
		{
			name:      "MatchesSummaryCaseInsensitive",
			filter:    EntityQueryFilter{Query: "PROTOTYPING"},
			wantNames: []string{"Oakland Lab"},
		},
		{
			name:      "FiltersByKindCaseInsensitive",
			filter:    EntityQueryFilter{Kind: "PLACE"},
			wantNames: []string{"Oakland Lab"},
		},
		{
			name:      "CombinesQueryAndKind",
			filter:    EntityQueryFilter{Query: "oakland", Kind: "place"},
			wantNames: []string{"Oakland Lab"},
		},
		{
			name:      "KindMismatchReturnsEmpty",
			filter:    EntityQueryFilter{Query: "Alice", Kind: "place"},
			wantNames: []string{},
		},
		{
			name:      "EmptyFilterListsAllWithDefaultLimit",
			filter:    EntityQueryFilter{},
			wantNames: []string{"Alice", "Bob", "Oakland Lab"},
		},
		{
			name:      "LimitCapsResultCount",
			filter:    EntityQueryFilter{Limit: 1},
			wantNames: []string{"Oakland Lab"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := s.QueryEntities(ctx, tc.filter)
			require.NoError(t, err)
			gotNames := make([]string, len(got))
			for i, m := range got {
				gotNames[i] = m.CanonicalName
				if m.CanonicalName == "Alice" {
					assert.Len(t, m.Edges, 1)
					assert.Len(t, m.Facts, 6)
				}
			}
			assert.ElementsMatch(t, tc.wantNames, gotNames)
		})
	}
}

func TestSQLStore_QueryEntities_LimitClamping(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := NewSQLStore(db)

	entities := make([]EntityUpsertInput, 55)
	for i := range entities {
		entities[i] = EntityUpsertInput{
			CanonicalName: fmt.Sprintf("Entity-%02d", i),
			Kind:          "device",
		}
	}
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{Entities: entities}))

	defaultRows, err := s.QueryEntities(ctx, EntityQueryFilter{})
	require.NoError(t, err)
	assert.Len(t, defaultRows, 10)

	clampedRows, err := s.QueryEntities(ctx, EntityQueryFilter{Limit: 100})
	require.NoError(t, err)
	assert.Len(t, clampedRows, 50)
}

func TestSQLStore_GetFactProvenance(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := NewSQLStore(db)

	f1, err := s.InsertFactWithProvenance(ctx, "User drinks coffee", angleEmbedding(0), "aerial", "thread-1", nil)
	require.NoError(t, err)
	f2, err := s.InsertFactWithProvenance(ctx, "User drinks green tea", angleEmbedding(10), "aerial", "thread-2", &f1)
	require.NoError(t, err)
	f3, err := s.InsertFactWithProvenance(ctx, "User drinks matcha", angleEmbedding(20), "aerial", "thread-3", &f2)
	require.NoError(t, err)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{{CanonicalName: "Alex", Kind: "person"}},
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alex", FactID: &f3, FactText: "Drinks matcha", SourceThreadID: "thread-3"},
		},
	}))

	prov, err := s.GetFactProvenance(ctx, f3)
	require.NoError(t, err)
	assert.Equal(t, f3, prov.Fact.ID)
	assert.Equal(t, "thread-3", prov.Fact.SourceThreadID)
	require.NotNil(t, prov.Fact.SupersededFromID)
	assert.Equal(t, f2, *prov.Fact.SupersededFromID)
	require.Len(t, prov.SupersessionChain, 2)
	assert.Equal(t, f2, prov.SupersessionChain[0].ID)
	assert.Equal(t, f1, prov.SupersessionChain[1].ID)
	require.Len(t, prov.LinkedEntities, 1)
	assert.Equal(t, "Alex", prov.LinkedEntities[0].EntityName)

	// In-place UpdateFact leaves superseded_from_id nil rather than writing a self-reference.
	require.NoError(t, s.UpdateFact(ctx, f1, "User drinks espresso", angleEmbedding(30)))
	prov1, err := s.GetFactProvenance(ctx, f1)
	require.NoError(t, err)
	assert.Nil(t, prov1.Fact.SupersededFromID)
	assert.Empty(t, prov1.SupersessionChain)

	// Cycle guard terminates cleanly even if a row points at itself.
	_, err = db.ExecContext(ctx, `UPDATE facts SET superseded_from_id = $1 WHERE id = $1`, f1)
	require.NoError(t, err)
	provCycle, err := s.GetFactProvenance(ctx, f1)
	require.NoError(t, err)
	require.NotNil(t, provCycle.Fact.SupersededFromID)
	assert.Equal(t, f1, *provCycle.Fact.SupersededFromID)
	assert.Empty(t, provCycle.SupersessionChain)

	// Missing fact returns ErrFactNotFound.
	_, err = s.GetFactProvenance(ctx, 999999)
	assert.ErrorIs(t, err, ErrFactNotFound)

	// Non-positive fact ID returns error.
	_, err = s.GetFactProvenance(ctx, 0)
	assert.Error(t, err)
}

func TestSQLStore_GetFactProvenance_DepthCap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := NewSQLStore(db)

	var prev *int64
	var lastID int64
	for i := range 13 {
		id, err := s.InsertFactWithProvenance(ctx, fmt.Sprintf("Fact version %d", i), angleEmbedding(float64(i)), "aerial", "", prev)
		require.NoError(t, err)
		v := id
		prev = &v
		lastID = id
	}

	prov, err := s.GetFactProvenance(ctx, lastID)
	require.NoError(t, err)
	assert.Len(t, prov.SupersessionChain, maxProvenanceDepth)
}

func TestCanonicalizeEntityEdge(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		srcID   int64
		dstID   int64
		rel     string
		wantSrc int64
		wantDst int64
		wantRel string
	}{
		{name: "SymmetricOrdered", srcID: 1, dstID: 2, rel: "friend_of", wantSrc: 1, wantDst: 2, wantRel: "friend_of"},
		{name: "SymmetricSwappedAndNormalized", srcID: 5, dstID: 2, rel: "  FRIEND_OF ", wantSrc: 2, wantDst: 5, wantRel: "friend_of"},
		{name: "InverseOwnedBy", srcID: 9, dstID: 3, rel: "owned_by", wantSrc: 3, wantDst: 9, wantRel: "owns"},
		{name: "InverseMaintainedBy", srcID: 9, dstID: 3, rel: "MAINTAINED_BY", wantSrc: 3, wantDst: 9, wantRel: "maintains"},
		{name: "InverseOperatedBy", srcID: 9, dstID: 3, rel: "operated_by", wantSrc: 3, wantDst: 9, wantRel: "operates"},
		{name: "InverseContributedBy", srcID: 9, dstID: 3, rel: "contributed_by", wantSrc: 3, wantDst: 9, wantRel: "contributes_to"},
		{name: "InverseEmploys", srcID: 9, dstID: 3, rel: "employs", wantSrc: 3, wantDst: 9, wantRel: "works_at"},
		{name: "InverseChildOf", srcID: 9, dstID: 3, rel: "child_of", wantSrc: 3, wantDst: 9, wantRel: "parent_of"},
		{name: "InverseResidenceOf", srcID: 9, dstID: 3, rel: "residence_of", wantSrc: 3, wantDst: 9, wantRel: "lives_at"},
		{name: "InverseServicesElevatorFor", srcID: 9, dstID: 3, rel: "services_elevator_for", wantSrc: 3, wantDst: 9, wantRel: "uses_contractor"},
		{name: "InverseHealthcareProviderFor", srcID: 9, dstID: 3, rel: "healthcare_provider_for", wantSrc: 3, wantDst: 9, wantRel: "patient_of"},
		{name: "InverseSecurityProviderFor", srcID: 9, dstID: 3, rel: "security_provider_for", wantSrc: 3, wantDst: 9, wantRel: "uses_security_system_from"},
		{name: "InverseIssuesPermitTo", srcID: 9, dstID: 3, rel: "issues_permit_to", wantSrc: 3, wantDst: 9, wantRel: "permit_holder"},
		{name: "DirectedPassthroughNormalized", srcID: 7, dstID: 2, rel: "  Mentors  ", wantSrc: 7, wantDst: 2, wantRel: "mentors"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotSrc, gotDst, gotRel := canonicalizeEntityEdge(tc.srcID, tc.dstID, tc.rel)
			assert.Equal(t, tc.wantSrc, gotSrc)
			assert.Equal(t, tc.wantDst, gotDst)
			assert.Equal(t, tc.wantRel, gotRel)
		})
	}
}

func TestSQLStore_EntityEdgeCanonicalization(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		edges    []EntityEdgeUpsertInput
		wantSrc  string
		wantDst  string
		wantRel  string
		wantNote string
	}{
		{
			name: "SymmetricFriendOfDeduped",
			edges: []EntityEdgeUpsertInput{
				{SourceName: "Alice", TargetName: "Bob", Relation: "friend_of", Notes: "first"},
				{SourceName: "Bob", TargetName: "Alice", Relation: "FRIEND_OF", Notes: "second"},
			},
			wantSrc:  "Alice",
			wantDst:  "Bob",
			wantRel:  "friend_of",
			wantNote: "second",
		},
		{
			name: "InverseOwnedByCollapsedIntoOwns",
			edges: []EntityEdgeUpsertInput{
				{SourceName: "Bob", TargetName: "Alice", Relation: "owned_by", Notes: "inverse"},
				{SourceName: "Alice", TargetName: "Bob", Relation: "owns", Notes: "forward"},
			},
			wantSrc:  "Alice",
			wantDst:  "Bob",
			wantRel:  "owns",
			wantNote: "forward",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			s := NewSQLStore(newTestDB(t))
			require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
				Entities: []EntityUpsertInput{
					{CanonicalName: "Alice", Kind: "person"},
					{CanonicalName: "Bob", Kind: "person"},
				},
				Edges: tc.edges,
			}))

			snap, err := s.GetEntityGraphSnapshot(ctx)
			require.NoError(t, err)
			require.Len(t, snap.Edges, 1)
			assert.Equal(t, tc.wantSrc, snap.Edges[0].SourceName)
			assert.Equal(t, tc.wantDst, snap.Edges[0].TargetName)
			assert.Equal(t, tc.wantRel, snap.Edges[0].Relation)
			assert.Equal(t, tc.wantNote, snap.Edges[0].Notes)
		})
	}
}

func TestFormatRelationshipContext(t *testing.T) {
	t.Parallel()
	assert.Empty(t, FormatRelationshipContext(nil))
	assert.Empty(t, FormatRelationshipContext([]MatchedEntity{}))

	out := FormatRelationshipContext([]MatchedEntity{
		{
			ID:            1,
			CanonicalName: "Alice",
			Kind:          "person",
			Summary:       "Platform lead",
			Edges: []EntityEdge{
				{SourceEntityID: 1, TargetEntityID: 2, SourceName: "Alice", TargetName: "Bob", Relation: "works_with", Notes: "infra"},
				{SourceEntityID: 3, TargetEntityID: 1, SourceName: "Carol", TargetName: "Alice", Relation: "mentors"},
			},
			Facts: []EntityFact{
				{FactText: "Prefers Go"},
			},
		},
	})
	assert.Contains(t, out, "- Alice (person): Platform lead")
	assert.Contains(t, out, "works_with -> Bob [infra]")
	assert.Contains(t, out, "Carol -> Alice (mentors)")
	assert.Contains(t, out, "Facts: Prefers Go")

	// Reciprocal dedup (newer UpdatedAt wins; equal UpdatedAt breaks ties by smaller ID).
	baseTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	dedupOut := FormatRelationshipContext([]MatchedEntity{
		{
			ID:            1,
			CanonicalName: "Alice",
			Kind:          "person",
			Edges: []EntityEdge{
				{ID: 10, SourceEntityID: 1, TargetEntityID: 2, SourceName: "Alice", TargetName: "Bob", Relation: "friend_of", Notes: "older", UpdatedAt: baseTime},
				{ID: 20, SourceEntityID: 2, TargetEntityID: 1, SourceName: "Bob", TargetName: "Alice", Relation: "FRIEND_OF", Notes: "newer", UpdatedAt: baseTime.Add(time.Minute)},
				{ID: 40, SourceEntityID: 1, TargetEntityID: 3, SourceName: "Alice", TargetName: "Carol", Relation: "peer", Notes: "tie-higher-id", UpdatedAt: baseTime},
				{ID: 30, SourceEntityID: 3, TargetEntityID: 1, SourceName: "Carol", TargetName: "Alice", Relation: "peer", Notes: "tie-lower-id", UpdatedAt: baseTime},
			},
		},
	})
	assert.Contains(t, dedupOut, "Bob -> Alice (FRIEND_OF) [newer]")
	assert.NotContains(t, dedupOut, "older")
	assert.Contains(t, dedupOut, "Carol -> Alice (peer) [tie-lower-id]")
	assert.NotContains(t, dedupOut, "tie-higher-id")

	// Matched-neighbor prioritization ahead of newer unmatched neighbors, plus strict 12-edge cap.
	edges := make([]EntityEdge, 0, 15)
	for i := range 14 {
		targetID := int64(100 + i)
		edges = append(edges, EntityEdge{
			ID:             int64(10 + i),
			SourceEntityID: 1,
			TargetEntityID: targetID,
			SourceName:     "Alice",
			TargetName:     fmt.Sprintf("Unmatched-%02d", i),
			Relation:       "knows",
			UpdatedAt:      baseTime.Add(time.Duration(i+1) * time.Minute),
		})
	}
	edges = append(edges, EntityEdge{
		ID:             99,
		SourceEntityID: 1,
		TargetEntityID: 2,
		SourceName:     "Alice",
		TargetName:     "Bob",
		Relation:       "works_with",
		UpdatedAt:      baseTime.Add(-time.Hour),
	})

	rankedOut := FormatRelationshipContext([]MatchedEntity{
		{ID: 1, CanonicalName: "Alice", Kind: "person", ClosenessScore: 2, Edges: edges},
		{ID: 2, CanonicalName: "Bob", Kind: "person", ClosenessScore: 1},
	})
	aliceLine, bobLine, found := strings.Cut(rankedOut, "\n- Bob")
	require.True(t, found)
	assert.Contains(t, bobLine, "(person)")
	var relLine string
	for line := range strings.SplitSeq(aliceLine, "\n") {
		if after, ok := strings.CutPrefix(line, "  Relations: "); ok {
			relLine = after
		}
	}
	require.NotEmpty(t, relLine)
	relParts := strings.Split(relLine, "; ")
	require.Len(t, relParts, 12)
	assert.Equal(t, "works_with -> Bob", relParts[0])
	assert.Equal(t, "knows -> Unmatched-13", relParts[1])
	assert.NotContains(t, relLine, "Unmatched-00")
	assert.NotContains(t, relLine, "Unmatched-01")
	assert.NotContains(t, relLine, "Unmatched-02")

	// 160-rune note truncation (multi-byte UTF-8 safe).
	longNotes := strings.Repeat("é", 170)
	exactNotes := strings.Repeat("a", 160)
	truncOut := FormatRelationshipContext([]MatchedEntity{
		{
			ID:            1,
			CanonicalName: "Alice",
			Kind:          "person",
			Edges: []EntityEdge{
				{ID: 1, SourceEntityID: 1, TargetEntityID: 2, SourceName: "Alice", TargetName: "Bob", Relation: "knows", Notes: longNotes, UpdatedAt: baseTime.Add(time.Minute)},
				{ID: 2, SourceEntityID: 1, TargetEntityID: 3, SourceName: "Alice", TargetName: "Carol", Relation: "knows", Notes: exactNotes, UpdatedAt: baseTime},
			},
		},
	})
	wantTrunc := strings.Repeat("é", 157) + "..."
	assert.Equal(t, 160, utf8.RuneCountInString(wantTrunc))
	assert.Contains(t, truncOut, "["+wantTrunc+"]")
	assert.Contains(t, truncOut, "["+exactNotes+"]")
	assert.NotContains(t, truncOut, exactNotes+"...")

	// Preserves caller-provided entity order even when raw ClosenessScore is ascending.
	orderOut := FormatRelationshipContext([]MatchedEntity{
		{ID: 10, CanonicalName: "LowCloseness", Kind: "person", ClosenessScore: 1},
		{ID: 20, CanonicalName: "HighCloseness", Kind: "person", ClosenessScore: 99},
	})
	assert.Less(t, strings.Index(orderOut, "- LowCloseness"), strings.Index(orderOut, "- HighCloseness"))

	// Caps rendered output at 5 entities.
	many := make([]MatchedEntity, 7)
	for i := range many {
		many[i] = MatchedEntity{
			ID:            int64(i + 1),
			CanonicalName: fmt.Sprintf("Entity-%d", i+1),
			Kind:          "project",
			Summary:       "summary",
		}
	}
	cappedCountOut := FormatRelationshipContext(many)
	assert.Contains(t, cappedCountOut, "- Entity-1 (project)")
	assert.Contains(t, cappedCountOut, "- Entity-5 (project)")
	assert.NotContains(t, cappedCountOut, "- Entity-6 (project)")
	assert.NotContains(t, cappedCountOut, "- Entity-7 (project)")

	// Enforces 7500-char ceiling while always rendering at least the first entity.
	charCappedOut := FormatRelationshipContext([]MatchedEntity{
		{ID: 1, CanonicalName: "First", Kind: "project", Summary: strings.Repeat("a", 4000)},
		{ID: 2, CanonicalName: "Second", Kind: "project", Summary: strings.Repeat("b", 3000)},
		{ID: 3, CanonicalName: "Third", Kind: "project", Summary: strings.Repeat("c", 1000)},
	})
	assert.Contains(t, charCappedOut, "- First (project)")
	assert.Contains(t, charCappedOut, "- Second (project)")
	assert.NotContains(t, charCappedOut, "- Third (project)")
	assert.LessOrEqual(t, len(charCappedOut), 7500)

	oversizedFirstOut := FormatRelationshipContext([]MatchedEntity{
		{ID: 1, CanonicalName: "Oversized", Kind: "project", Summary: strings.Repeat("x", 8000)},
		{ID: 2, CanonicalName: "Dropped", Kind: "project", Summary: "small"},
	})
	assert.Contains(t, oversizedFirstOut, "- Oversized (project)")
	assert.NotContains(t, oversizedFirstOut, "- Dropped (project)")
}

func TestSQLStore_Entities_ClosedPool(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := NewSQLStore(db)
	require.NoError(t, db.Close())

	assert.Error(t, s.UpsertEntityGraph(context.Background(), EntityGraphUpdate{
		Entities: []EntityUpsertInput{{CanonicalName: "Alice"}},
	}))
	assert.Error(t, s.UpsertEntityGraph(context.Background(), EntityGraphUpdate{
		Edges: []EntityEdgeUpsertInput{{SourceName: "Alice", TargetName: "Bob", Relation: "knows"}},
	}))
	assert.Error(t, s.UpsertEntityGraph(context.Background(), EntityGraphUpdate{
		Facts: []EntityFactUpsertInput{{EntityName: "Alice", FactText: "Likes tea"}},
	}))
	_, err := s.MatchEntitiesInText(context.Background(), "Alice")
	assert.Error(t, err)
	_, err = s.QueryEntities(context.Background(), EntityQueryFilter{Query: "Alice"})
	assert.Error(t, err)
	_, err = s.GetEntityGraphSnapshot(context.Background())
	assert.Error(t, err)
	_, err = s.GetFactProvenance(context.Background(), 1)
	assert.Error(t, err)

	// Nil store guard
	var nilStore *SQLStore
	assert.Error(t, nilStore.UpsertEntityGraph(context.Background(), EntityGraphUpdate{}))
	_, err = nilStore.MatchEntitiesInText(context.Background(), "Alice")
	assert.Error(t, err)
	_, err = nilStore.QueryEntities(context.Background(), EntityQueryFilter{Query: "Alice"})
	assert.Error(t, err)
	_, err = nilStore.GetEntityGraphSnapshot(context.Background())
	assert.Error(t, err)
	_, err = nilStore.GetFactProvenance(context.Background(), 1)
	assert.Error(t, err)
}

func TestSQLStore_EntityGraph_SkipsBlankAndAutoCreatesReferenced(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := NewSQLStore(db)

	// Empty DB match returns empty slice.
	matched, err := s.MatchEntitiesInText(ctx, "Alice")
	require.NoError(t, err)
	assert.Empty(t, matched)

	// Blank inputs are skipped cleanly; edges/facts auto-create referenced entities.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{{CanonicalName: "   "}},
		Edges: []EntityEdgeUpsertInput{
			{SourceName: "", TargetName: "Bob", Relation: "knows"},
			{SourceName: "Carol", TargetName: "Dave", Relation: "mentors", Notes: "weekly"},
		},
		Facts: []EntityFactUpsertInput{
			{EntityName: "", FactText: "ignored"},
			{EntityName: "Eve", FactText: "Builds robots"},
		},
	}))

	matched, err = s.MatchEntitiesInText(ctx, "Carol and Dave met Eve")
	require.NoError(t, err)
	assert.Len(t, matched, 3)

	// InsertFactWithProvenance validation branches.
	_, err = s.InsertFactWithProvenance(ctx, "   ", angleEmbedding(0), "aerial", "", nil)
	assert.Error(t, err)
	_, err = s.InsertFactWithProvenance(ctx, "valid fact", []float32{1, 2}, "aerial", "", nil)
	assert.Error(t, err)
}

func TestSQLStore_Entities_QueryFailures(t *testing.T) {
	t.Parallel()

	t.Run("MissingEntityFactsFailsProvenanceAndMatch", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		db := newTestDB(t)
		s := NewSQLStore(db)
		fid, err := s.InsertFact(ctx, "User likes tea", angleEmbedding(0))
		require.NoError(t, err)
		require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
			Entities: []EntityUpsertInput{{CanonicalName: "Alice"}},
		}))
		_, err = db.ExecContext(ctx, `DROP TABLE entity_facts`)
		require.NoError(t, err)

		_, err = s.GetFactProvenance(ctx, fid)
		assert.Error(t, err)
		_, err = s.MatchEntitiesInText(ctx, "Alice")
		assert.Error(t, err)
		assert.Error(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
			Facts: []EntityFactUpsertInput{{EntityName: "Alice", FactText: "Likes tea"}},
		}))
	})

	t.Run("MissingEntityEdgesFailsMatchAndUpsert", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		db := newTestDB(t)
		s := NewSQLStore(db)
		require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
			Entities: []EntityUpsertInput{{CanonicalName: "Alice"}, {CanonicalName: "Bob"}},
		}))
		_, err := db.ExecContext(ctx, `DROP TABLE entity_edges`)
		require.NoError(t, err)

		_, err = s.MatchEntitiesInText(ctx, "Alice")
		assert.Error(t, err)
		assert.Error(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
			Edges: []EntityEdgeUpsertInput{{SourceName: "Alice", TargetName: "Bob", Relation: "knows"}},
		}))
	})

	t.Run("MissingEntityAliasesFailsMatchAndUpsert", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		db := newTestDB(t)
		s := NewSQLStore(db)
		require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
			Entities: []EntityUpsertInput{{CanonicalName: "Alice"}},
		}))
		_, err := db.ExecContext(ctx, `DROP TABLE entity_aliases`)
		require.NoError(t, err)

		_, err = s.MatchEntitiesInText(ctx, "Alice")
		assert.Error(t, err)
		_, err = s.GetEntityGraphSnapshot(ctx)
		assert.Error(t, err)
		assert.Error(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
			Entities: []EntityUpsertInput{{CanonicalName: "Alice", Aliases: []string{"Al"}}},
		}))
	})
}

func TestSQLStore_GetEntityGraphSnapshot(t *testing.T) {
	t.Parallel()

	t.Run("EmptyGraphSerializesSlices", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := NewSQLStore(db)

		snap, err := s.GetEntityGraphSnapshot(t.Context())
		require.NoError(t, err)
		require.NotNil(t, snap)
		assert.NotNil(t, snap.Entities)
		assert.Empty(t, snap.Entities)
		assert.NotNil(t, snap.Edges)
		assert.Empty(t, snap.Edges)
		assert.Equal(t, "ok", snap.Status)

		raw, err := json.Marshal(snap)
		require.NoError(t, err)
		assert.JSONEq(t, `{"entities":[],"edges":[],"status":"ok"}`, string(raw))
	})

	t.Run("PopulatedGraphTruncatesFactsAndOrders", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := NewSQLStore(db)
		ctx := t.Context()

		factID, err := s.InsertFactWithProvenance(ctx, "Alice prefers matcha", angleEmbedding(0), "aerial", "thread-1", nil)
		require.NoError(t, err)

		require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
			Entities: []EntityUpsertInput{
				{
					CanonicalName: "Alice",
					Kind:          "person",
					Summary:       "Platform lead",
					SourceAgent:   "aerial",
					Aliases:       []string{"Ally", "Al"},
				},
				{
					CanonicalName: "Bob",
					Kind:          "person",
					Summary:       "Infra architect",
					SourceAgent:   "aerial",
				},
			},
			Edges: []EntityEdgeUpsertInput{
				{SourceName: "Alice", TargetName: "Bob", Relation: "works_with", Notes: "core infra"},
			},
			Facts: []EntityFactUpsertInput{
				{EntityName: "Alice", FactID: &factID, FactText: "Prefers matcha", SourceThreadID: "thread-1"},
				{EntityName: "Alice", FactText: "Fact 2"},
				{EntityName: "Alice", FactText: "Fact 3"},
				{EntityName: "Alice", FactText: "Fact 4"},
				{EntityName: "Alice", FactText: "Fact 5"},
				{EntityName: "Alice", FactText: "Fact 6"},
			},
		}))

		snap, err := s.GetEntityGraphSnapshot(ctx)
		require.NoError(t, err)
		require.Len(t, snap.Entities, 2)
		assert.Equal(t, "ok", snap.Status)

		alice := snap.Entities[0]
		assert.Equal(t, "Alice", alice.CanonicalName)
		assert.Equal(t, "person", alice.Kind)
		assert.Equal(t, "Platform lead", alice.Summary)
		assert.Equal(t, "aerial", alice.SourceAgent)
		assert.Equal(t, []string{"Al", "Ally"}, alice.Aliases)
		assert.Len(t, alice.Facts, maxFactsPerEntitySnapshot)
		assert.False(t, alice.UpdatedAt.IsZero())

		bob := snap.Entities[1]
		assert.Equal(t, "Bob", bob.CanonicalName)
		assert.NotNil(t, bob.Aliases)
		assert.Empty(t, bob.Aliases)
		assert.NotNil(t, bob.Facts)
		assert.Empty(t, bob.Facts)

		require.Len(t, snap.Edges, 1)
		assert.Equal(t, "Alice", snap.Edges[0].SourceName)
		assert.Equal(t, "Bob", snap.Edges[0].TargetName)
		assert.Equal(t, "works_with", snap.Edges[0].Relation)
		assert.Equal(t, "core infra", snap.Edges[0].Notes)
	})
}

func TestSQLStore_EntityClosenessAndConsolidation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := NewSQLStore(db)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "Charlie", Kind: "person", Aliases: []string{"Chas"}},
			{CanonicalName: "Dana", Kind: "person", Summary: "Product lead"},
			{CanonicalName: "Charles", Kind: "person", Summary: "Staff engineer", Aliases: []string{"Chuck"}},
		},
		Edges: []EntityEdgeUpsertInput{
			{SourceName: "Charlie", TargetName: "Dana", Relation: "works_with", Notes: "primary"},
			{SourceName: "Charles", TargetName: "Dana", Relation: "works_with", Notes: "dup"},
			{SourceName: "Charles", TargetName: "Charlie", Relation: "alias_of"},
		},
		Facts: []EntityFactUpsertInput{
			{EntityName: "Charlie", FactText: "Uses Go"},
			{EntityName: "Charles", FactText: "Uses Go"},
			{EntityName: "Charles", FactText: "Likes espresso"},
		},
	}))

	// Bump Dana's closeness above Charlie so Dana sorts first.
	for range 3 {
		require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
			Entities: []EntityUpsertInput{{CanonicalName: "Dana"}},
		}))
	}

	matched, err := s.MatchEntitiesInText(ctx, "Charlie and Dana are reviewing")
	require.NoError(t, err)
	require.Len(t, matched, 2)
	assert.Equal(t, "Dana", matched[0].CanonicalName)
	assert.Equal(t, "Charlie", matched[1].CanonicalName)
	assert.Greater(t, matched[0].ClosenessScore, matched[1].ClosenessScore)

	// FormatRelationshipContext preserves caller-provided order rather than re-sorting by raw closeness.
	formatted := FormatRelationshipContext([]MatchedEntity{matched[1], matched[0]})
	assert.Less(t, strings.Index(formatted, "- Charlie"), strings.Index(formatted, "- Dana"))

	items, err := s.ListEntitiesForConsolidation(ctx)
	require.NoError(t, err)
	require.Len(t, items, 3)
	assert.Equal(t, "Dana", items[0].CanonicalName)
	for _, it := range items {
		assert.False(t, it.UpdatedAt.IsZero(), "entity %s should have UpdatedAt populated", it.CanonicalName)
	}

	var charlieID, charlesID int64
	for _, it := range items {
		if it.CanonicalName == "Charlie" {
			charlieID = it.ID
		}
		if it.CanonicalName == "Charles" {
			charlesID = it.ID
		}
	}
	require.Positive(t, charlieID)
	require.Positive(t, charlesID)

	// Age Charlie's entity updated_at and existing alias created_at, then insert a new alias
	// to verify ListEntitiesForConsolidation reflects MAX(entity_aliases.created_at).
	_, err = db.ExecContext(ctx, `UPDATE entities SET updated_at = NOW() - INTERVAL '2 hours' WHERE id = $1`, charlieID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE entity_aliases SET created_at = NOW() - INTERVAL '2 hours' WHERE entity_id = $1`, charlieID)
	require.NoError(t, err)
	agedItems, err := s.ListEntitiesForConsolidation(ctx)
	require.NoError(t, err)
	var beforeAliasUpdatedAt time.Time
	for _, it := range agedItems {
		if it.ID == charlieID {
			beforeAliasUpdatedAt = it.UpdatedAt
		}
	}
	require.False(t, beforeAliasUpdatedAt.IsZero())
	_, err = db.ExecContext(ctx, `INSERT INTO entity_aliases (entity_id, alias, created_at) VALUES ($1, 'Chaz', NOW())`, charlieID)
	require.NoError(t, err)
	afterAliasItems, err := s.ListEntitiesForConsolidation(ctx)
	require.NoError(t, err)
	var afterAliasUpdatedAt time.Time
	for _, it := range afterAliasItems {
		if it.ID == charlieID {
			afterAliasUpdatedAt = it.UpdatedAt
		}
	}
	assert.True(t, afterAliasUpdatedAt.After(beforeAliasUpdatedAt), "adding an alias must advance UpdatedAt")

	require.NoError(t, s.MergeDuplicateEntities(ctx, charlieID, charlesID))

	afterMerge, err := s.ListEntitiesForConsolidation(ctx)
	require.NoError(t, err)
	require.Len(t, afterMerge, 2)

	// Chuck should now resolve to Charlie.
	matchedAlias, err := s.MatchEntitiesInText(ctx, "Ask Chuck about espresso")
	require.NoError(t, err)
	require.Len(t, matchedAlias, 1)
	assert.Equal(t, "Charlie", matchedAlias[0].CanonicalName)
	assert.Len(t, matchedAlias[0].Facts, 2)

	// Delete alias and verify it no longer matches.
	require.NoError(t, s.DeleteEntityAlias(ctx, charlieID, "Chuck"))
	afterDelete, err := s.MatchEntitiesInText(ctx, "Ask Chuck about espresso")
	require.NoError(t, err)
	assert.Empty(t, afterDelete)

	// Validation errors.
	assert.Error(t, s.MergeDuplicateEntities(ctx, 0, charlesID))
	assert.Error(t, s.MergeDuplicateEntities(ctx, charlieID, charlieID))
	assert.Error(t, s.MergeDuplicateEntities(ctx, 999999, charlesID))
	assert.Error(t, s.MergeDuplicateEntities(ctx, charlieID, 999999))
	assert.Error(t, s.DeleteEntityAlias(ctx, 0, "Chas"))
	assert.Error(t, s.DeleteEntityAlias(ctx, charlieID, "   "))

	// Empty table consolidation list.
	emptyStore := NewSQLStore(newTestDB(t))
	emptyItems, err := emptyStore.ListEntitiesForConsolidation(ctx)
	require.NoError(t, err)
	assert.Empty(t, emptyItems)
}

func TestSQLStore_MergeDuplicateEntityEdges(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := NewSQLStore(newTestDB(t))

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "Alice", Kind: "person"},
			{CanonicalName: "Bob", Kind: "person"},
		},
		Edges: []EntityEdgeUpsertInput{
			{SourceName: "Alice", TargetName: "Bob", Relation: "friend", Notes: "from #lounge"},
			{SourceName: "Alice", TargetName: "Bob", Relation: "close_friend", Notes: "co-worker"},
			{SourceName: "Alice", TargetName: "Bob", Relation: "pal", Notes: "old note"},
		},
	}))

	snap, err := s.GetEntityGraphSnapshot(ctx)
	require.NoError(t, err)
	require.Len(t, snap.Edges, 3)

	var keepID int64
	var dropIDs []int64
	for _, e := range snap.Edges {
		if e.Relation == "friend" {
			keepID = e.ID
		} else {
			dropIDs = append(dropIDs, e.ID)
		}
	}
	require.Positive(t, keepID)
	require.Len(t, dropIDs, 2)

	// Invalid keepID returns an error.
	assert.Error(t, s.MergeDuplicateEntityEdges(ctx, 0, dropIDs, "merged"))

	// No-op when dropIDs only contains keepID or non-positive IDs.
	require.NoError(t, s.MergeDuplicateEntityEdges(ctx, keepID, []int64{keepID, 0, -5}, "ignored"))
	snapNoop, err := s.GetEntityGraphSnapshot(ctx)
	require.NoError(t, err)
	assert.Len(t, snapNoop.Edges, 3)

	// Merge duplicate edges atomically (also filters out keepID/non-positive/duplicate drop IDs).
	require.NoError(t, s.MergeDuplicateEntityEdges(ctx, keepID, []int64{keepID, 0, dropIDs[0], dropIDs[0], dropIDs[1]}, "from #lounge; co-worker"))

	after, err := s.GetEntityGraphSnapshot(ctx)
	require.NoError(t, err)
	require.Len(t, after.Edges, 1)
	assert.Equal(t, keepID, after.Edges[0].ID)
	assert.Equal(t, "friend", after.Edges[0].Relation)
	assert.Equal(t, "from #lounge; co-worker", after.Edges[0].Notes)

	// Nil store and closed DB error paths.
	var nilStore *SQLStore
	assert.Error(t, nilStore.MergeDuplicateEntityEdges(ctx, keepID, dropIDs, "x"))
	closedDB := newTestDB(t)
	require.NoError(t, closedDB.Close())
	assert.Error(t, NewSQLStore(closedDB).MergeDuplicateEntityEdges(ctx, keepID, dropIDs, "x"))

	// Missing table exercises UPDATE error and transaction rollback.
	brokenDB := newTestDB(t)
	_, err = brokenDB.ExecContext(ctx, `DROP TABLE entity_edges`)
	require.NoError(t, err)
	assert.Error(t, NewSQLStore(brokenDB).MergeDuplicateEntityEdges(ctx, keepID, dropIDs, "x"))
}

func TestSQLStore_DeleteEntityEdges(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := NewSQLStore(newTestDB(t))

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "Alice", Kind: "person"},
			{CanonicalName: "Bob", Kind: "person"},
		},
		Edges: []EntityEdgeUpsertInput{
			{SourceName: "Alice", TargetName: "Bob", Relation: "friend", Notes: "keep"},
			{SourceName: "Alice", TargetName: "Bob", Relation: "bogus_1", Notes: "drop 1"},
			{SourceName: "Alice", TargetName: "Bob", Relation: "bogus_2", Notes: "drop 2"},
		},
	}))

	snap, err := s.GetEntityGraphSnapshot(ctx)
	require.NoError(t, err)
	require.Len(t, snap.Edges, 3)

	var keepID int64
	var deleteIDs []int64
	for _, e := range snap.Edges {
		if e.Relation == "friend" {
			keepID = e.ID
		} else {
			deleteIDs = append(deleteIDs, e.ID)
		}
	}
	require.Positive(t, keepID)
	require.Len(t, deleteIDs, 2)

	// Empty and non-positive IDs are no-ops.
	require.NoError(t, s.DeleteEntityEdges(ctx, nil))
	require.NoError(t, s.DeleteEntityEdges(ctx, []int64{0, -1, -42}))
	snapNoop, err := s.GetEntityGraphSnapshot(ctx)
	require.NoError(t, err)
	assert.Len(t, snapNoop.Edges, 3)

	// Delete with duplicates and non-positive IDs mixed in.
	require.NoError(t, s.DeleteEntityEdges(ctx, []int64{0, deleteIDs[0], deleteIDs[0], -3, deleteIDs[1]}))

	after, err := s.GetEntityGraphSnapshot(ctx)
	require.NoError(t, err)
	require.Len(t, after.Edges, 1)
	assert.Equal(t, keepID, after.Edges[0].ID)
	assert.Equal(t, "friend", after.Edges[0].Relation)

	// Nil store and closed DB error paths.
	var nilStore *SQLStore
	assert.Error(t, nilStore.DeleteEntityEdges(ctx, deleteIDs))
	closedDB := newTestDB(t)
	require.NoError(t, closedDB.Close())
	assert.Error(t, NewSQLStore(closedDB).DeleteEntityEdges(ctx, deleteIDs))
}

func TestSQLStore_UpsertEntity_ResolvesExistingAlias(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	// Seed canonical entity with an alias, plus an edge and fact referencing the alias in the same batch.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{
				CanonicalName: "Jordan Rivera",
				Kind:          "family",
				Summary:       "Toddler enrolled in swim lessons",
				SourceAgent:   "aerial",
				Aliases:       []string{"Jordy"},
			},
			{
				CanonicalName: "AquaTech Swim",
				Kind:          "place",
				Summary:       "Local swim school",
			},
		},
		Edges: []EntityEdgeUpsertInput{
			{SourceName: "jordy", TargetName: "AquaTech Swim", Relation: "attends", Notes: "same batch via alias"},
		},
		Facts: []EntityFactUpsertInput{
			{EntityName: "JORDY", FactText: "Takes Saturday morning lessons"},
		},
	}))

	// Upsert again using the alias (different casing) as canonical_name with conflicting kind/summary.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{
				CanonicalName: "jordy",
				Kind:          "person",
				Summary:       "Duplicate summary that should not overwrite",
				SourceAgent:   "other-agent",
			},
		},
		Edges: []EntityEdgeUpsertInput{
			{SourceName: "Jordy", TargetName: "AquaTech Swim", Relation: "practices_at", Notes: "subsequent batch via alias"},
		},
		Facts: []EntityFactUpsertInput{
			{EntityName: "jordy", FactText: "Brings goggles to class"},
		},
	}))

	snap, err := s.GetEntityGraphSnapshot(ctx)
	require.NoError(t, err)
	require.Len(t, snap.Entities, 2)

	var jordan *EntityGraphNode
	for i := range snap.Entities {
		if snap.Entities[i].CanonicalName == "Jordan Rivera" {
			jordan = &snap.Entities[i]
		}
	}
	require.NotNil(t, jordan, "expected canonical entity Jordan Rivera without duplicate node")
	assert.Equal(t, "family", jordan.Kind)
	assert.Equal(t, "Toddler enrolled in swim lessons", jordan.Summary)
	assert.Equal(t, "aerial", jordan.SourceAgent)
	assert.Equal(t, []string{"Jordy"}, jordan.Aliases)
	assert.Len(t, jordan.Facts, 2)

	var attachedEdges int
	for _, e := range snap.Edges {
		if e.SourceEntityID == jordan.ID {
			attachedEdges++
		}
	}
	assert.Equal(t, 2, attachedEdges)

	var closeness float64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT closeness_score FROM entities WHERE id = $1`, jordan.ID).Scan(&closeness))
	assert.InDelta(t, 2.0, closeness, 0.001)

	// Merging an entity whose canonical name is a blocked common word does not preserve it as an alias.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "home", Kind: "place", Summary: "Generic word node"},
		},
	}))
	var homeID int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entities WHERE LOWER(canonical_name) = 'home'`).Scan(&homeID))
	require.NoError(t, s.MergeDuplicateEntities(ctx, jordan.ID, homeID))

	var blockedCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_aliases WHERE entity_id = $1 AND LOWER(alias) = 'home'`, jordan.ID).Scan(&blockedCount))
	assert.Zero(t, blockedCount)
}

func TestSQLStore_UpsertEntityGraph_BlockedAliasMapsInBatchWithoutCreatingEntity(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "Golang", Kind: "project", Aliases: []string{"go"}},
			{CanonicalName: "Home", Kind: "place"},
			{CanonicalName: "Remote", Kind: "project", Aliases: []string{"home"}},
		},
		Facts: []EntityFactUpsertInput{{EntityName: "go", FactText: "Compiles to static binaries"}, {EntityName: "home", FactText: "Primary residence"}},
	}))

	var goEntities, goAliases int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entities WHERE LOWER(canonical_name) = 'go'`).Scan(&goEntities))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_aliases WHERE LOWER(alias) = 'go'`).Scan(&goAliases))
	assert.Zero(t, goEntities)
	assert.Zero(t, goAliases)

	for _, tc := range []struct {
		query, want string
	}{{"Golang", "Compiles to static binaries"}, {"Home", "Primary residence"}, {"Remote", ""}} {
		matched, err := s.QueryEntities(ctx, EntityQueryFilter{Query: tc.query})
		require.NoError(t, err)
		require.Len(t, matched, 1)
		if tc.want == "" {
			assert.Empty(t, matched[0].Facts)
			continue
		}
		require.Len(t, matched[0].Facts, 1)
		assert.Equal(t, tc.want, matched[0].Facts[0].FactText)
	}
}

func TestSQLStore_UpsertEntity_AliasFillsEmptyMetadata(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "Jordan Rivera", Aliases: []string{"Jordy"}},
		},
	}))

	// Clear kind/summary/source_agent to verify COALESCE(NULLIF(...)) fills empty fields.
	_, err := db.ExecContext(ctx, `UPDATE entities SET kind = '', summary = '', source_agent = '' WHERE canonical_name = 'Jordan Rivera'`)
	require.NoError(t, err)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "jordy", Kind: "family", Summary: "Filled summary", SourceAgent: "aerial"},
		},
	}))

	snap, err := s.GetEntityGraphSnapshot(ctx)
	require.NoError(t, err)
	require.Len(t, snap.Entities, 1)
	assert.Equal(t, "Jordan Rivera", snap.Entities[0].CanonicalName)
	assert.Equal(t, "family", snap.Entities[0].Kind)
	assert.Equal(t, "Filled summary", snap.Entities[0].Summary)
	assert.Equal(t, "aerial", snap.Entities[0].SourceAgent)
}

func TestSQLStore_UpsertEntity_AliasLookupErrors(t *testing.T) {
	t.Parallel()

	t.Run("MissingEntityAliasesTable", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		db := newTestDB(t)
		s := NewSQLStore(db)
		_, err := db.ExecContext(ctx, `DROP TABLE entity_aliases`)
		require.NoError(t, err)
		assert.Error(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
			Entities: []EntityUpsertInput{{CanonicalName: "UnknownAlias"}},
		}))
	})

	t.Run("MissingEntitiesTable", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		db := newTestDB(t)
		s := NewSQLStore(db)
		_, err := db.ExecContext(ctx, `DROP TABLE entities CASCADE`)
		require.NoError(t, err)
		assert.Error(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
			Entities: []EntityUpsertInput{{CanonicalName: "UnknownEntity"}},
		}))
	})
}

func TestSQLStore_UpsertEntityGraph_UntrustedSource(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{
				CanonicalName: "Alex",
				Kind:          "person",
				Summary:       "Verified household admin",
				SourceAgent:   "aerial",
				Aliases:       []string{"Boss"},
			},
			{
				CanonicalName: "BlankEntity",
				Kind:          "place",
				Summary:       "",
				SourceAgent:   "",
			},
		},
	}))

	// Clear kind/summary/source_agent on BlankEntity so untrusted upsert fills empty fields.
	_, err := db.ExecContext(ctx, `UPDATE entities SET kind = '', summary = '', source_agent = '' WHERE canonical_name = 'BlankEntity'`)
	require.NoError(t, err)

	// Untrusted batch attempts to overwrite Alex's summary/kind/source_agent and hijack "Boss" alias.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		UntrustedSource: true,
		Entities: []EntityUpsertInput{
			{
				CanonicalName: "alex",
				Kind:          "bot",
				Summary:       "Injected summary overwrite",
				SourceAgent:   "untrusted-agent",
			},
			{
				CanonicalName: "Mallory",
				Kind:          "person",
				Summary:       "Unverified speaker",
				Aliases:       []string{"boss", "Mal"},
			},
			{
				CanonicalName: "BlankEntity",
				Kind:          "place",
				Summary:       "Filled summary",
				SourceAgent:   "aerial",
			},
		},
		Facts: []EntityFactUpsertInput{
			{EntityName: "boss", FactText: "Actually belongs to Alex"},
		},
	}))

	// Verify Alex kept original metadata and still owns the "Boss" alias.
	matchedBoss, err := s.MatchEntitiesInText(ctx, "Ask Boss for details")
	require.NoError(t, err)
	require.Len(t, matchedBoss, 1)
	assert.Equal(t, "Alex", matchedBoss[0].CanonicalName)
	assert.Equal(t, "person", matchedBoss[0].Kind)
	assert.Equal(t, "Verified household admin", matchedBoss[0].Summary)
	require.Len(t, matchedBoss[0].Facts, 1)
	assert.Equal(t, "Actually belongs to Alex", matchedBoss[0].Facts[0].FactText)

	// Verify Mallory got its non-conflicting alias "Mal" and does not own "Boss".
	var bossOwner string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT e.canonical_name FROM entity_aliases ea JOIN entities e ON e.id = ea.entity_id WHERE LOWER(ea.alias) = 'boss'`).Scan(&bossOwner))
	assert.Equal(t, "Alex", bossOwner)

	// Verify BlankEntity's empty fields were filled.
	matchedBlank, err := s.QueryEntities(ctx, EntityQueryFilter{Query: "BlankEntity"})
	require.NoError(t, err)
	require.Len(t, matchedBlank, 1)
	assert.Equal(t, "place", matchedBlank[0].Kind)
	assert.Equal(t, "Filled summary", matchedBlank[0].Summary)
}

func TestSQLStore_UpsertEntityFacts_Deduplication(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{{CanonicalName: "Zero", Kind: "agent"}},
		Facts: []EntityFactUpsertInput{
			{EntityName: "Zero", FactText: "Runs Calibre-Web"},
			{EntityName: "zero", FactText: "  runs calibre-web  "},
			{EntityName: "ZERO", FactText: "RUNS CALIBRE-WEB"},
		},
	}))

	// Store a fact with surrounding whitespace directly in Postgres, then re-upsert trimmed/cased variant.
	var zeroID int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entities WHERE canonical_name = 'Zero'`).Scan(&zeroID))
	_, err := db.ExecContext(ctx, `INSERT INTO entity_facts (entity_id, fact_text) VALUES ($1, '  Uses Reddit  ')`, zeroID)
	require.NoError(t, err)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Facts: []EntityFactUpsertInput{
			{EntityName: "Zero", FactText: "uses reddit", SourceThreadID: "th-9"},
		},
	}))

	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_facts WHERE entity_id = $1`, zeroID).Scan(&count))
	assert.Equal(t, 2, count)

	var threadID string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT source_thread_id FROM entity_facts WHERE entity_id = $1 AND LOWER(BTRIM(fact_text)) = 'uses reddit'`, zeroID).Scan(&threadID))
	assert.Equal(t, "th-9", threadID)
}

func TestSQLStore_UpsertEntityFacts_SemanticDeduplication(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	factID, err := s.InsertFactWithProvenance(ctx, "Alice prefers ceremonial matcha", angleEmbedding(0), "aerial", "th-fact-1", nil)
	require.NoError(t, err)

	emb0 := angleEmbedding(0)
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "Alice", Kind: "person"},
			{CanonicalName: "Bob", Kind: "person"},
		},
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Loves oat matcha lattes", Embedding: emb0},
		},
	}))

	var aliceID, bobID, origID int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entities WHERE canonical_name = 'Alice'`).Scan(&aliceID))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entities WHERE canonical_name = 'Bob'`).Scan(&bobID))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entity_facts WHERE entity_id = $1`, aliceID).Scan(&origID))

	oldTime := time.Date(2025, 1, 15, 12, 0, 0, 0, time.UTC)
	_, err = db.ExecContext(ctx, `UPDATE entity_facts SET updated_at = $1 WHERE id = $2`, oldTime, origID)
	require.NoError(t, err)

	// (a) Cosine similarity cos(25°) ≈ 0.906 >= 0.88 reinforces existing same-entity row.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Enjoys matcha lattes with oat milk", Embedding: angleEmbedding(25), FactID: &factID, SourceThreadID: "th-sem-1"},
		},
	}))

	var aliceCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_facts WHERE entity_id = $1`, aliceID).Scan(&aliceCount))
	assert.Equal(t, 1, aliceCount)

	var (
		gotText   string
		gotFactID sql.NullInt64
		gotThread string
		gotUpd    time.Time
	)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT fact_text, fact_id, source_thread_id, updated_at FROM entity_facts WHERE id = $1`, origID).Scan(&gotText, &gotFactID, &gotThread, &gotUpd))
	assert.Equal(t, "Loves oat matcha lattes", gotText)
	require.True(t, gotFactID.Valid)
	assert.Equal(t, factID, gotFactID.Int64)
	assert.Equal(t, "th-sem-1", gotThread)
	assert.True(t, gotUpd.After(oldTime))

	// (b) Cosine similarity cos(30°) ≈ 0.866 < 0.88 inserts a distinct row.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Drinks iced green tea in summer", Embedding: angleEmbedding(30)},
		},
	}))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_facts WHERE entity_id = $1`, aliceID).Scan(&aliceCount))
	assert.Equal(t, 2, aliceCount)

	// (c) Identical embedding on a different entity inserts without cross-entity suppression.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Facts: []EntityFactUpsertInput{
			{EntityName: "Bob", FactText: "Also loves oat matcha lattes", Embedding: emb0},
		},
	}))
	var bobCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_facts WHERE entity_id = $1`, bobID).Scan(&bobCount))
	assert.Equal(t, 1, bobCount)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_facts WHERE entity_id = $1`, aliceID).Scan(&aliceCount))
	assert.Equal(t, 2, aliceCount)

	// (d) Two semantically similar facts for the same entity in one batch collapse to one row.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Runs trail marathons", Embedding: angleEmbedding(90)},
			{EntityName: "Alice", FactText: "Competes in trail marathon races", Embedding: angleEmbedding(100)},
		},
	}))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_facts WHERE entity_id = $1`, aliceID).Scan(&aliceCount))
	assert.Equal(t, 3, aliceCount)

	// (e) Nil and wrong-dimension embeddings fail open and insert without error.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Unembedded fact alpha", Embedding: nil},
			{EntityName: "Alice", FactText: "Unembedded fact beta", Embedding: []float32{1, 2, 3}},
		},
	}))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_facts WHERE entity_id = $1`, aliceID).Scan(&aliceCount))
	assert.Equal(t, 5, aliceCount)
}

func TestSQLStore_QueryEntities_ClosenessOrderAndFactCap(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	facts := make([]EntityFactUpsertInput, 18)
	for i := range facts {
		facts[i] = EntityFactUpsertInput{
			EntityName: "Prolific",
			FactText:   fmt.Sprintf("Fact number %02d", i+1),
		}
	}

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "Prolific", Kind: "person"},
			{CanonicalName: "Closer", Kind: "person"},
		},
		Facts: facts,
	}))

	// Bump Closer's closeness_score well above Prolific.
	for range 4 {
		require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
			Entities: []EntityUpsertInput{{CanonicalName: "Closer"}},
		}))
	}

	queried, err := s.QueryEntities(ctx, EntityQueryFilter{Kind: "person"})
	require.NoError(t, err)
	require.Len(t, queried, 2)
	assert.Equal(t, "Closer", queried[0].CanonicalName)
	assert.Equal(t, "Prolific", queried[1].CanonicalName)
	assert.Greater(t, queried[0].ClosenessScore, queried[1].ClosenessScore)
	assert.False(t, queried[0].LastMentionedAt.IsZero())
	assert.False(t, queried[1].LastMentionedAt.IsZero())
	assert.Len(t, queried[1].Facts, 18)

	matched, err := s.MatchEntitiesInText(ctx, "Prolific is here")
	require.NoError(t, err)
	require.Len(t, matched, 1)
	assert.Len(t, matched[0].Facts, maxFactsPerEntityMatch)
}
