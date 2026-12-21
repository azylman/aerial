package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pgvector/pgvector-go"
	"github.com/samber/oops"
)

const (
	maxProvenanceDepth                = 10
	maxFactsPerEntitySnapshot         = 5
	maxFactsPerEntityMatch            = 10
	maxFactsPerEntityQuery            = 50
	maxFactsPerEntityQueryCap         = 100
	defaultUnembeddedBatchLimit       = 100
	maxEdgesPerEntityMatch            = 12
	maxEdgeNotesRunes                 = 160
	minMatchTermRunes                 = 2
	defaultEntityQueryLimit           = 10
	maxEntityQueryLimit               = 50
	maxEntitiesPerRelationshipContext = 5
	maxRelationshipContextChars       = 7500
	entityRelevanceSemanticWeight     = 0.70
	entityRelevanceClosenessWeight    = 0.30
	entityRelevanceSparseFloor        = 0.50
)

func isBlockedEntityAlias(alias string) bool {
	norm := strings.ToLower(strings.TrimSpace(alias))
	if utf8.RuneCountInString(norm) < minMatchTermRunes {
		return true
	}
	switch norm {
	case "link", "home", "work", "mail", "test", "code", "book", "file", "page", "chat", "time", "date", "name", "user", "help", "info", "data", "note", "plan", "list", "task", "call", "send", "read", "open", "save", "sync", "prod", "main", "root", "node", "host", "port", "path", "logs", "docs", "apps", "tool", "news", "week", "days", "ac", "npm", "go", "ok", "no", "hi":
		return true
	}
	return false
}

var symmetricEntityRelations = map[string]struct{}{
	"friend_of": {}, "spouse": {}, "spouse_of": {}, "partner_of": {}, "collaborates_with": {},
	"household_member": {}, "peer": {}, "lives_with": {}, "shares_tasks_with": {}, "attended_wedding_with": {},
	"acquaintance": {}, "knows": {}, "interacts_with": {}, "github_contact": {}, "works_with": {},
}

var inverseEntityRelations = map[string]string{
	"owned_by":                "owns",
	"maintained_by":           "maintains",
	"operated_by":             "operates",
	"contributed_by":          "contributes_to",
	"employs":                 "works_at",
	"child_of":                "parent_of",
	"residence_of":            "lives_at",
	"services_elevator_for":   "uses_contractor",
	"healthcare_provider_for": "patient_of",
	"security_provider_for":   "uses_security_system_from",
	"issues_permit_to":        "permit_holder",
}

func normalizeRelation(relation string) string {
	return strings.ToLower(strings.TrimSpace(relation))
}

func canonicalizeEntityEdge(srcID, dstID int64, relation string) (int64, int64, string) {
	rel := normalizeRelation(relation)
	if forward, ok := inverseEntityRelations[rel]; ok {
		return dstID, srcID, forward
	}
	if _, ok := symmetricEntityRelations[rel]; ok && srcID > dstID {
		return dstID, srcID, rel
	}
	return srcID, dstID, rel
}

// Entity represents a node in the relational entity graph.
type Entity struct {
	ID            int64     `json:"id"`
	CanonicalName string    `json:"canonical_name"`
	Kind          string    `json:"kind"`
	Summary       string    `json:"summary"`
	SourceAgent   string    `json:"source_agent,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// EntityAlias represents an alternative name for an entity.
type EntityAlias struct {
	ID        int64     `json:"id"`
	EntityID  int64     `json:"entity_id"`
	Alias     string    `json:"alias"`
	CreatedAt time.Time `json:"created_at"`
}

// EntityEdge represents a directed relationship between two entities.
type EntityEdge struct {
	ID             int64     `json:"id"`
	SourceEntityID int64     `json:"source_entity_id"`
	TargetEntityID int64     `json:"target_entity_id"`
	SourceName     string    `json:"source_name,omitempty"`
	TargetName     string    `json:"target_name,omitempty"`
	Relation       string    `json:"relation"`
	Notes          string    `json:"notes,omitempty"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// EntityFact represents a fact linked to an entity.
type EntityFact struct {
	ID             int64     `json:"id"`
	EntityID       int64     `json:"entity_id"`
	EntityName     string    `json:"entity_name,omitempty"`
	FactID         *int64    `json:"fact_id,omitempty"`
	FactText       string    `json:"fact_text"`
	Embedding      []float32 `json:"-"`
	SourceThreadID string    `json:"source_thread_id,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// MatchedEntity is an entity matched in inbound text along with its edges and recent facts.
type MatchedEntity struct {
	ID                 int64        `json:"id"`
	CanonicalName      string       `json:"canonical_name"`
	Kind               string       `json:"kind"`
	Summary            string       `json:"summary"`
	ClosenessScore     float64      `json:"closeness_score,omitempty"`
	FactRelevanceScore float64      `json:"fact_relevance_score,omitempty"`
	HasEmbeddedFacts   bool         `json:"has_embedded_facts,omitempty"`
	LastMentionedAt    time.Time    `json:"last_mentioned_at,omitempty"`
	Edges              []EntityEdge `json:"edges"`
	Facts              []EntityFact `json:"facts"`
}

// EntityConsolidationItem summarizes an entity for duplicate detection and consolidation.
type EntityConsolidationItem struct {
	ID              int64     `json:"id"`
	CanonicalName   string    `json:"canonical_name"`
	Kind            string    `json:"kind"`
	Summary         string    `json:"summary"`
	Aliases         []string  `json:"aliases"`
	ClosenessScore  float64   `json:"closeness_score"`
	LastMentionedAt time.Time `json:"last_mentioned_at"`
	EdgeCount       int       `json:"edge_count"`
	FactCount       int       `json:"fact_count"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// EntityGraphNode represents a node in the full relational entity graph snapshot.
type EntityGraphNode struct {
	ID            int64        `json:"id"`
	CanonicalName string       `json:"canonical_name"`
	Kind          string       `json:"kind"`
	Summary       string       `json:"summary"`
	SourceAgent   string       `json:"source_agent,omitempty"`
	Aliases       []string     `json:"aliases"`
	Facts         []EntityFact `json:"facts"`
	UpdatedAt     time.Time    `json:"updated_at"`
}

// EntityGraphSnapshot represents the full relational entity graph for visualization.
type EntityGraphSnapshot struct {
	Entities []EntityGraphNode `json:"entities"`
	Edges    []EntityEdge      `json:"edges"`
	Status   string            `json:"status,omitempty"`
}

// EntityQueryFilter defines optional filters for querying the relational entity graph.
type EntityQueryFilter struct {
	Query      string
	Kind       string
	Limit      int
	FactsLimit int
}

// FactProvenance captures a fact, its supersession chain, and linked entity_facts.
type FactProvenance struct {
	Fact              Fact         `json:"fact"`
	SupersessionChain []Fact       `json:"supersession_chain"`
	LinkedEntities    []EntityFact `json:"linked_entities"`
}

// EntityUpsertInput describes an entity node and optional aliases to upsert.
type EntityUpsertInput struct {
	CanonicalName string   `json:"canonical_name"`
	Kind          string   `json:"kind,omitempty"`
	Summary       string   `json:"summary,omitempty"`
	SourceAgent   string   `json:"source_agent,omitempty"`
	Aliases       []string `json:"aliases,omitempty"`
}

// EntityEdgeUpsertInput describes a directed edge between two named entities.
type EntityEdgeUpsertInput struct {
	SourceName string `json:"source_name"`
	TargetName string `json:"target_name"`
	Relation   string `json:"relation"`
	Notes      string `json:"notes,omitempty"`
}

// EntityFactUpsertInput describes a fact linked to a named entity.
type EntityFactUpsertInput struct {
	EntityName     string    `json:"entity_name"`
	FactID         *int64    `json:"fact_id,omitempty"`
	FactText       string    `json:"fact_text"`
	Embedding      []float32 `json:"-"`
	SourceThreadID string    `json:"source_thread_id,omitempty"`
}

// EntityGraphUpdate encapsulates an entity graph upsert batch.
type EntityGraphUpdate struct {
	Entities        []EntityUpsertInput     `json:"entities,omitempty"`
	Edges           []EntityEdgeUpsertInput `json:"edges,omitempty"`
	Facts           []EntityFactUpsertInput `json:"facts,omitempty"`
	UntrustedSource bool                    `json:"untrusted_source,omitempty"`
}

func (s *SQLStore) getFactByID(ctx context.Context, id int64) (*Fact, error) {
	query := `SELECT id, fact_text, created_at,
		COALESCE(last_reinforced_at, created_at),
		COALESCE(reinforce_count, 1),
		source_agent, source_thread_id, superseded_from_id
		FROM facts WHERE id = $1`
	var f Fact
	var createdAt, lastReinforced FactTime
	var supersededFrom sql.NullInt64
	err := s.db.QueryRowContext(ctx, query, id).Scan(
		&f.ID, &f.FactText, &createdAt, &lastReinforced,
		&f.ReinforceCount, &f.SourceAgent, &f.SourceThreadID, &supersededFrom,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrFactNotFound
	}
	if err != nil {
		return nil, oops.In(errDomain).With("fact_id", id).Wrapf(err, "failed to load fact")
	}
	f.CreatedAt = createdAt.Time
	f.LastReinforcedAt = lastReinforced.Time
	if supersededFrom.Valid {
		v := supersededFrom.Int64
		f.SupersededFromID = &v
	}
	return &f, nil
}

// GetFactProvenance returns a fact along with its supersession chain (up to depth 10 with cycle guard)
// and any linked entity_facts rows.
func (s *SQLStore) GetFactProvenance(ctx context.Context, factID int64) (*FactProvenance, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	if factID <= 0 {
		return nil, oops.In(errDomain).Errorf("fact_id must be positive")
	}

	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	root, err := s.getFactByID(queryCtx, factID)
	if err != nil {
		return nil, err
	}

	chain := make([]Fact, 0)
	visited := map[int64]struct{}{root.ID: {}}
	nextID := root.SupersededFromID
	for depth := 0; nextID != nil && depth < maxProvenanceDepth; depth++ {
		if _, seen := visited[*nextID]; seen {
			break
		}
		visited[*nextID] = struct{}{}
		prev, loadErr := s.getFactByID(queryCtx, *nextID)
		if errors.Is(loadErr, ErrFactNotFound) {
			break
		}
		if loadErr != nil {
			return nil, loadErr
		}
		chain = append(chain, *prev)
		nextID = prev.SupersededFromID
	}

	linked, err := s.getEntityFactsByFactID(queryCtx, root.ID)
	if err != nil {
		return nil, err
	}

	return &FactProvenance{
		Fact:              *root,
		SupersessionChain: chain,
		LinkedEntities:    linked,
	}, nil
}

func (s *SQLStore) queryEachRow(ctx context.Context, op, query string, scanFn func(*sql.Rows) error, args ...any) error {
	if err := s.checkDB(); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to query %s", op)
	}
	defer rows.Close()
	for rows.Next() {
		if scanErr := scanFn(rows); scanErr != nil {
			return oops.In(errDomain).Wrapf(scanErr, "failed to scan %s", op)
		}
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return oops.In(errDomain).Wrapf(rowsErr, "failed to read %s rows", op)
	}
	return nil
}

func (s *SQLStore) getEntityFactsByFactID(ctx context.Context, factID int64) ([]EntityFact, error) {
	query := `SELECT ef.id, ef.entity_id, e.canonical_name, ef.fact_id, ef.fact_text, ef.source_thread_id, ef.created_at, ef.updated_at
		FROM entity_facts ef
		JOIN entities e ON e.id = ef.entity_id
		WHERE ef.fact_id = $1
		ORDER BY ef.updated_at DESC, ef.id DESC`
	return s.queryEntityFacts(ctx, "linked entity facts", query, factID)
}

func (s *SQLStore) upsertEntity(ctx context.Context, name, kind, summary, sourceAgent string, untrusted bool) (int64, error) {
	name = strings.TrimSpace(name)
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = "person"
	}
	summary = strings.TrimSpace(summary)
	agent := strings.TrimSpace(sourceAgent)
	if agent == "" {
		agent = s.effectiveStack()
	}
	var existingID int64
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT id FROM entities WHERE LOWER(canonical_name) = LOWER($1) LIMIT 1`,
		name,
	).Scan(&existingID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, oops.In(errDomain).With("canonical_name", name).Wrapf(err, "failed to look up entity by canonical name")
	}
	if existingID == 0 {
		var aliasEntityID int64
		aliasErr := s.db.QueryRowContext(
			ctx,
			`SELECT entity_id FROM entity_aliases WHERE LOWER(alias) = LOWER($1) LIMIT 1`,
			name,
		).Scan(&aliasEntityID)
		if aliasErr != nil && !errors.Is(aliasErr, sql.ErrNoRows) {
			return 0, oops.In(errDomain).With("canonical_name", name).Wrapf(aliasErr, "failed to look up entity alias")
		}
		if aliasErr == nil {
			updateByAliasQuery := `UPDATE entities SET
				kind = COALESCE(NULLIF(kind, ''), $2),
				summary = COALESCE(NULLIF(summary, ''), $3),
				source_agent = COALESCE(NULLIF(source_agent, ''), $4),
				closeness_score = closeness_score + 1.0,
				last_mentioned_at = NOW(),
				updated_at = NOW()
				WHERE id = $1
				RETURNING id`
			var updatedID int64
			if err := s.db.QueryRowContext(ctx, updateByAliasQuery, aliasEntityID, kind, summary, agent).Scan(&updatedID); err != nil {
				return 0, oops.In(errDomain).With("canonical_name", name).With("entity_id", aliasEntityID).Wrapf(err, "failed to update entity matched by alias")
			}
			return updatedID, nil
		}
	}

	query := `INSERT INTO entities (canonical_name, kind, summary, source_agent, closeness_score, last_mentioned_at)
		VALUES ($1, $2, $3, $4, 1.0, NOW())
		ON CONFLICT (LOWER(canonical_name)) DO UPDATE SET
			kind = COALESCE(NULLIF(EXCLUDED.kind, ''), entities.kind),
			summary = COALESCE(NULLIF(EXCLUDED.summary, ''), entities.summary),
			source_agent = COALESCE(NULLIF(EXCLUDED.source_agent, ''), entities.source_agent),
			closeness_score = entities.closeness_score + 1.0,
			last_mentioned_at = NOW(),
			updated_at = NOW()
		RETURNING id`
	if untrusted {
		query = `INSERT INTO entities (canonical_name, kind, summary, source_agent, closeness_score, last_mentioned_at)
		VALUES ($1, $2, $3, $4, 1.0, NOW())
		ON CONFLICT (LOWER(canonical_name)) DO UPDATE SET
			kind = COALESCE(NULLIF(entities.kind, ''), EXCLUDED.kind),
			summary = COALESCE(NULLIF(entities.summary, ''), EXCLUDED.summary),
			source_agent = COALESCE(NULLIF(entities.source_agent, ''), EXCLUDED.source_agent),
			closeness_score = entities.closeness_score + 1.0,
			last_mentioned_at = NOW(),
			updated_at = NOW()
		RETURNING id`
	}
	var id int64
	if err := s.db.QueryRowContext(ctx, query, name, kind, summary, agent).Scan(&id); err != nil {
		return 0, oops.In(errDomain).With("canonical_name", name).Wrapf(err, "failed to upsert entity")
	}
	return id, nil
}

func (s *SQLStore) resolveEntityID(ctx context.Context, nameToID map[string]int64, name string, untrusted bool) (int64, error) {
	trimmed := strings.TrimSpace(name)
	key := strings.ToLower(trimmed)
	if id, ok := nameToID[key]; ok {
		return id, nil
	}
	id, err := s.upsertEntity(ctx, trimmed, "person", "", "", untrusted)
	if err != nil {
		return 0, err
	}
	nameToID[key] = id
	return id, nil
}

// UpsertEntityGraph atomically upserts entities, aliases, edges, and entity facts.
func (s *SQLStore) UpsertEntityGraph(ctx context.Context, update EntityGraphUpdate) error {
	if err := s.checkDB(); err != nil {
		return err
	}
	queryCtx, cancel := withTimeout(ctx, 10*time.Second)
	defer cancel()

	nameToID := make(map[string]int64, len(update.Entities))
	if err := s.upsertEntityNodes(queryCtx, nameToID, update.Entities, update.UntrustedSource); err != nil {
		return err
	}
	if err := s.upsertEntityEdges(queryCtx, nameToID, update.Edges, update.UntrustedSource); err != nil {
		return err
	}
	return s.upsertEntityFacts(queryCtx, nameToID, update.Facts, update.UntrustedSource)
}

func (s *SQLStore) upsertEntityNodes(ctx context.Context, nameToID map[string]int64, entities []EntityUpsertInput, untrusted bool) error {
	for _, ent := range entities {
		name := strings.TrimSpace(ent.CanonicalName)
		if name == "" {
			continue
		}
		id, err := s.upsertEntity(ctx, name, ent.Kind, ent.Summary, ent.SourceAgent, untrusted)
		if err != nil {
			return err
		}
		nameToID[strings.ToLower(name)] = id

		if err := s.upsertEntityAliases(ctx, nameToID, id, ent.Aliases, untrusted); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLStore) upsertEntityAliases(ctx context.Context, nameToID map[string]int64, id int64, aliases []string, untrusted bool) error {
	for _, alias := range aliases {
		trimmedAlias := strings.TrimSpace(alias)
		aliasKey := strings.ToLower(trimmedAlias)
		if isBlockedEntityAlias(trimmedAlias) {
			if aliasKey != "" {
				if _, exists := nameToID[aliasKey]; !exists {
					nameToID[aliasKey] = id
				}
			}
			continue
		}
		aliasQuery := `INSERT INTO entity_aliases (entity_id, alias)
			VALUES ($1, $2)
			ON CONFLICT (LOWER(alias)) DO UPDATE SET entity_id = EXCLUDED.entity_id`
		if untrusted {
			aliasQuery = `INSERT INTO entity_aliases (entity_id, alias)
			VALUES ($1, $2)
			ON CONFLICT (LOWER(alias)) DO NOTHING`
		}
		res, aliasErr := s.db.ExecContext(ctx, aliasQuery, id, trimmedAlias)
		if aliasErr != nil {
			return oops.In(errDomain).With("alias", trimmedAlias).Wrapf(aliasErr, "failed to upsert entity alias")
		}
		if untrusted {
			if affected, affErr := res.RowsAffected(); affErr == nil && affected == 0 {
				continue
			}
		}
		nameToID[aliasKey] = id
	}
	return nil
}

func (s *SQLStore) upsertEntityEdges(ctx context.Context, nameToID map[string]int64, edges []EntityEdgeUpsertInput, untrusted bool) error {
	for _, edge := range edges {
		srcName := strings.TrimSpace(edge.SourceName)
		dstName := strings.TrimSpace(edge.TargetName)
		relation := strings.TrimSpace(edge.Relation)
		if srcName == "" || dstName == "" || relation == "" {
			continue
		}
		srcID, err := s.resolveEntityID(ctx, nameToID, srcName, untrusted)
		if err != nil {
			return err
		}
		dstID, err := s.resolveEntityID(ctx, nameToID, dstName, untrusted)
		if err != nil {
			return err
		}
		srcID, dstID, relation = canonicalizeEntityEdge(srcID, dstID, relation)
		edgeQuery := `INSERT INTO entity_edges (source_entity_id, target_entity_id, relation, notes, updated_at)
			VALUES ($1, $2, $3, $4, NOW())
			ON CONFLICT (source_entity_id, target_entity_id, LOWER(relation)) DO UPDATE SET
				notes = COALESCE(NULLIF(EXCLUDED.notes, ''), entity_edges.notes),
				updated_at = NOW()`
		if _, edgeErr := s.db.ExecContext(ctx, edgeQuery, srcID, dstID, relation, strings.TrimSpace(edge.Notes)); edgeErr != nil {
			return oops.In(errDomain).With("relation", relation).Wrapf(edgeErr, "failed to upsert entity edge")
		}
	}
	return nil
}

type entityFactDedupKey struct {
	entityID  int64
	textLower string
}

func (s *SQLStore) upsertEntityFacts(ctx context.Context, nameToID map[string]int64, facts []EntityFactUpsertInput, untrusted bool) error {
	seen := make(map[entityFactDedupKey]struct{}, len(facts))
	for _, ef := range facts {
		entName := strings.TrimSpace(ef.EntityName)
		factText := strings.TrimSpace(ef.FactText)
		if entName == "" || factText == "" {
			continue
		}
		entID, err := s.resolveEntityID(ctx, nameToID, entName, untrusted)
		if err != nil {
			return err
		}
		key := entityFactDedupKey{
			entityID:  entID,
			textLower: strings.ToLower(factText),
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}

		emb := nullableVector(ef.Embedding)
		var existingID int64
		findErr := s.db.QueryRowContext(
			ctx,
			`SELECT id FROM entity_facts WHERE entity_id = $1 AND LOWER(BTRIM(fact_text)) = LOWER(BTRIM($2)) LIMIT 1`,
			entID, factText,
		).Scan(&existingID)
		if errors.Is(findErr, sql.ErrNoRows) && emb.Valid {
			findErr = s.db.QueryRowContext(
				ctx,
				`SELECT id FROM entity_facts
				 WHERE entity_id = $1 AND embedding IS NOT NULL AND (1.0 - (embedding <=> $2)) >= $3
				 ORDER BY embedding <=> $2 ASC, updated_at DESC, id DESC
				 LIMIT 1`,
				entID, emb.V, FactSemanticReinforceThreshold,
			).Scan(&existingID)
		}
		if findErr == nil {
			_, updErr := s.db.ExecContext(
				ctx,
				`UPDATE entity_facts SET fact_id = COALESCE($1, fact_id), source_thread_id = COALESCE(NULLIF($2, ''), source_thread_id), embedding = COALESCE(entity_facts.embedding, $3::vector(384)), updated_at = NOW() WHERE id = $4`,
				ef.FactID, strings.TrimSpace(ef.SourceThreadID), emb, existingID,
			)
			if updErr != nil {
				return oops.In(errDomain).Wrapf(updErr, "failed to update entity fact")
			}
			continue
		}
		if !errors.Is(findErr, sql.ErrNoRows) {
			return oops.In(errDomain).Wrapf(findErr, "failed to check existing entity fact")
		}
		_, insErr := s.db.ExecContext(
			ctx,
			`INSERT INTO entity_facts (entity_id, fact_id, fact_text, embedding, source_thread_id) VALUES ($1, $2, $3, $4::vector(384), $5)`,
			entID, ef.FactID, factText, emb, strings.TrimSpace(ef.SourceThreadID),
		)
		if insErr != nil {
			return oops.In(errDomain).Wrapf(insErr, "failed to insert entity fact")
		}
	}
	return nil
}

// containsWordBoundary returns true if termLower appears in textLower on Unicode word boundaries.
// Terms shorter than minMatchTermRunes are ignored.
func containsWordBoundary(textLower, termLower string) bool {
	if utf8.RuneCountInString(termLower) < minMatchTermRunes || textLower == "" {
		return false
	}
	offset := 0
	for offset <= len(textLower)-len(termLower) {
		idx := strings.Index(textLower[offset:], termLower)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(termLower)

		leftOK := true
		if start > 0 {
			prev, _ := utf8.DecodeLastRuneInString(textLower[:start])
			leftOK = !isWordRune(prev)
		}
		rightOK := true
		if end < len(textLower) {
			next, _ := utf8.DecodeRuneInString(textLower[end:])
			rightOK = !isWordRune(next)
		}
		if leftOK && rightOK {
			return true
		}
		_, step := utf8.DecodeRuneInString(textLower[start:])
		if step <= 0 {
			step = 1
		}
		offset = start + step
	}
	return false
}

func buildExcludeSet(excludeEntities []string) map[string]struct{} {
	set := make(map[string]struct{}, len(excludeEntities))
	for _, raw := range excludeEntities {
		if norm := strings.ToLower(strings.TrimSpace(raw)); norm != "" {
			set[norm] = struct{}{}
		}
	}
	return set
}

// MatchEntitiesInText performs a fast, non-LLM, case-insensitive word-boundary match of text
// against entities.canonical_name and entity_aliases.alias (ignoring <2-char aliases),
// returning up to maxEntitiesPerRelationshipContext matched entities with their edges and
// up to maxFactsPerEntityMatch most recent entity_facts each.
func (s *SQLStore) MatchEntitiesInText(ctx context.Context, text string) ([]MatchedEntity, error) {
	return s.MatchEntitiesInTextWithEmbedding(ctx, text, nil, nil)
}

// MatchEntitiesInTextWithEmbedding performs the same word-boundary match as MatchEntitiesInText,
// skipping any entity whose canonical_name or matched alias appears in excludeEntities
// (case-insensitive, trimmed), and lazily invoking embedFn only when at least one entity matches.
// When embedFn returns a 384-dim vector, attached facts are ranked by hybrid cosine similarity
// and recency with unembedded rows ordered last, and entities are ranked by blended semantic
// fact relevance plus log-scaled closeness; otherwise ranking falls back to recency for facts
// and log-scaled closeness for entities. Results are capped to maxEntitiesPerRelationshipContext.
func (s *SQLStore) MatchEntitiesInTextWithEmbedding(ctx context.Context, text string, excludeEntities []string, embedFn func(context.Context) []float32) ([]MatchedEntity, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	textLower := strings.ToLower(strings.TrimSpace(text))
	if textLower == "" {
		return []MatchedEntity{}, nil
	}

	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	excludeSet := buildExcludeSet(excludeEntities)
	byID, matchedSet, err := s.loadAndMatchEntities(queryCtx, textLower, excludeSet)
	if err != nil {
		return nil, err
	}
	if len(byID) == 0 {
		return []MatchedEntity{}, nil
	}
	if err = s.matchEntityAliases(queryCtx, textLower, byID, matchedSet, excludeSet); err != nil {
		return nil, err
	}
	if len(matchedSet) == 0 {
		return []MatchedEntity{}, nil
	}

	matchedIDs := make([]int64, 0, len(matchedSet))
	for id := range matchedSet {
		matchedIDs = append(matchedIDs, id)
	}
	slices.Sort(matchedIDs)

	var queryEmb []float32
	if embedFn != nil {
		if emb := embedFn(queryCtx); len(emb) == ExpectedEmbeddingDim {
			queryEmb = emb
		}
	}

	if err = s.attachMatchedEdges(queryCtx, matchedIDs, matchedSet, byID); err != nil {
		return nil, err
	}
	if err = s.attachMatchedFacts(queryCtx, matchedIDs, byID, maxFactsPerEntityMatch, queryEmb); err != nil {
		return nil, err
	}

	results := make([]MatchedEntity, 0, len(matchedIDs))
	for _, id := range matchedIDs {
		results = append(results, *byID[id])
	}
	sortMatchedEntitiesByRelevance(results, len(queryEmb) == ExpectedEmbeddingDim)
	if len(results) > maxEntitiesPerRelationshipContext {
		results = results[:maxEntitiesPerRelationshipContext]
	}
	return results, nil
}

// QueryEntities searches the relational entity graph by optional case-insensitive substring
// (canonical name, summary, or alias) and optional exact lowercase kind filter.
// Each returned MatchedEntity includes its incident edges and recent linked facts,
// ordered deterministically by updated_at DESC, id ASC.
func (s *SQLStore) QueryEntities(ctx context.Context, filter EntityQueryFilter) ([]MatchedEntity, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}

	queryLower := strings.ToLower(strings.TrimSpace(filter.Query))
	kindLower := strings.ToLower(strings.TrimSpace(filter.Kind))
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultEntityQueryLimit
	}
	if limit > maxEntityQueryLimit {
		limit = maxEntityQueryLimit
	}
	factsLimit := filter.FactsLimit
	if factsLimit <= 0 {
		factsLimit = maxFactsPerEntityQuery
	}
	if factsLimit > maxFactsPerEntityQueryCap {
		factsLimit = maxFactsPerEntityQueryCap
	}

	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	const sqlQuery = `SELECT e.id, e.canonical_name, e.kind, e.summary, e.closeness_score, e.last_mentioned_at
		FROM entities e
		WHERE ($1 = '' OR LOWER(e.kind) = $1)
		  AND ($2 = '' OR STRPOS(LOWER(e.canonical_name), $2) > 0
		       OR STRPOS(LOWER(e.summary), $2) > 0
		       OR EXISTS (
		           SELECT 1 FROM entity_aliases ea
		           WHERE ea.entity_id = e.id AND STRPOS(LOWER(ea.alias), $2) > 0
		       ))
		ORDER BY e.updated_at DESC, e.id ASC
		LIMIT $3`

	matchedIDs := make([]int64, 0)
	matchedSet := make(map[int64]struct{})
	byID := make(map[int64]*MatchedEntity)

	err := s.queryEachRow(queryCtx, "entities", sqlQuery, func(rows *sql.Rows) error {
		var m MatchedEntity
		var lastMentioned FactTime
		if err := rows.Scan(&m.ID, &m.CanonicalName, &m.Kind, &m.Summary, &m.ClosenessScore, &lastMentioned); err != nil {
			return err
		}
		m.LastMentionedAt = lastMentioned.Time
		m.Edges = []EntityEdge{}
		m.Facts = []EntityFact{}
		matchedIDs = append(matchedIDs, m.ID)
		matchedSet[m.ID] = struct{}{}
		byID[m.ID] = &m
		return nil
	}, kindLower, queryLower, limit)
	if err != nil {
		return nil, err
	}
	if len(matchedIDs) == 0 {
		return []MatchedEntity{}, nil
	}

	if err := s.attachMatchedEdges(queryCtx, matchedIDs, matchedSet, byID); err != nil {
		return nil, err
	}
	if err := s.attachMatchedFacts(queryCtx, matchedIDs, byID, factsLimit, nil); err != nil {
		return nil, err
	}

	results := make([]MatchedEntity, 0, len(matchedIDs))
	for _, id := range matchedIDs {
		results = append(results, *byID[id])
	}
	sortMatchedEntitiesByCloseness(results)
	return results, nil
}

// GetEntityGraphSnapshot returns the full relational entity graph (nodes with aliases and
// up to maxFactsPerEntitySnapshot recent facts, plus all directed edges).
func (s *SQLStore) GetEntityGraphSnapshot(ctx context.Context) (*EntityGraphSnapshot, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}

	queryCtx, cancel := withTimeout(ctx, 10*time.Second)
	defer cancel()

	nodes := make([]EntityGraphNode, 0)
	byID := make(map[int64]int)
	const entityQuery = `SELECT id, canonical_name, kind, summary, COALESCE(source_agent, ''), updated_at
		FROM entities
		ORDER BY id ASC`
	if err := s.queryEachRow(queryCtx, "entities", entityQuery, func(rows *sql.Rows) error {
		var node EntityGraphNode
		var updatedAt FactTime
		if err := rows.Scan(&node.ID, &node.CanonicalName, &node.Kind, &node.Summary, &node.SourceAgent, &updatedAt); err != nil {
			return err
		}
		node.Aliases = []string{}
		node.Facts = []EntityFact{}
		node.UpdatedAt = updatedAt.Time
		byID[node.ID] = len(nodes)
		nodes = append(nodes, node)
		return nil
	}); err != nil {
		return nil, err
	}

	if len(nodes) == 0 {
		return &EntityGraphSnapshot{
			Entities: nodes,
			Edges:    []EntityEdge{},
			Status:   "ok",
		}, nil
	}

	const aliasQuery = `SELECT entity_id, alias FROM entity_aliases ORDER BY alias ASC`
	if err := s.queryEachRow(queryCtx, "entity aliases", aliasQuery, func(rows *sql.Rows) error {
		var entityID int64
		var alias string
		if err := rows.Scan(&entityID, &alias); err != nil {
			return err
		}
		if idx, ok := byID[entityID]; ok {
			nodes[idx].Aliases = append(nodes[idx].Aliases, alias)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	const factQuery = `WITH ranked AS (
		SELECT id, entity_id, fact_id, fact_text, source_thread_id, created_at, updated_at,
		       ROW_NUMBER() OVER (PARTITION BY entity_id ORDER BY updated_at DESC, id DESC) AS rn
		FROM entity_facts
	)
	SELECT id, entity_id, fact_id, fact_text, source_thread_id, created_at, updated_at
	FROM ranked
	WHERE rn <= $1
	ORDER BY entity_id ASC, rn ASC`
	if err := s.queryEachRow(queryCtx, "entity facts", factQuery, func(rows *sql.Rows) error {
		var ef EntityFact
		var fid sql.NullInt64
		var createdAt, updatedAt FactTime
		if err := rows.Scan(&ef.ID, &ef.EntityID, &fid, &ef.FactText, &ef.SourceThreadID, &createdAt, &updatedAt); err != nil {
			return err
		}
		if fid.Valid {
			v := fid.Int64
			ef.FactID = &v
		}
		ef.CreatedAt = createdAt.Time
		ef.UpdatedAt = updatedAt.Time
		if idx, ok := byID[ef.EntityID]; ok {
			ef.EntityName = nodes[idx].CanonicalName
			nodes[idx].Facts = append(nodes[idx].Facts, ef)
		}
		return nil
	}, maxFactsPerEntitySnapshot); err != nil {
		return nil, err
	}

	edges := make([]EntityEdge, 0)
	const edgeQuery = `SELECT ee.id, ee.source_entity_id, ee.target_entity_id, src.canonical_name, dst.canonical_name, ee.relation, ee.notes, ee.updated_at
		FROM entity_edges ee
		JOIN entities src ON src.id = ee.source_entity_id
		JOIN entities dst ON dst.id = ee.target_entity_id
		ORDER BY ee.updated_at DESC, ee.id ASC`
	if err := s.queryEachRow(queryCtx, "entity edges", edgeQuery, func(rows *sql.Rows) error {
		var e EntityEdge
		var updatedAt FactTime
		if err := rows.Scan(&e.ID, &e.SourceEntityID, &e.TargetEntityID, &e.SourceName, &e.TargetName, &e.Relation, &e.Notes, &updatedAt); err != nil {
			return err
		}
		e.UpdatedAt = updatedAt.Time
		edges = append(edges, e)
		return nil
	}); err != nil {
		return nil, err
	}

	return &EntityGraphSnapshot{
		Entities: nodes,
		Edges:    edges,
		Status:   "ok",
	}, nil
}

func (s *SQLStore) loadAndMatchEntities(ctx context.Context, textLower string, excludeSet map[string]struct{}) (map[int64]*MatchedEntity, map[int64]struct{}, error) {
	byID := make(map[int64]*MatchedEntity)
	matchedSet := make(map[int64]struct{})
	err := s.queryEachRow(ctx, "entities", `SELECT id, canonical_name, kind, summary, closeness_score, last_mentioned_at FROM entities ORDER BY closeness_score DESC, last_mentioned_at DESC, id ASC`, func(rows *sql.Rows) error {
		var m MatchedEntity
		var lastMentioned FactTime
		if err := rows.Scan(&m.ID, &m.CanonicalName, &m.Kind, &m.Summary, &m.ClosenessScore, &lastMentioned); err != nil {
			return err
		}
		nameLower := strings.ToLower(strings.TrimSpace(m.CanonicalName))
		if _, excluded := excludeSet[nameLower]; excluded {
			return nil
		}
		m.LastMentionedAt = lastMentioned.Time
		m.Edges = []EntityEdge{}
		m.Facts = []EntityFact{}
		byID[m.ID] = &m
		if containsWordBoundary(textLower, nameLower) {
			matchedSet[m.ID] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return byID, matchedSet, nil
}

func (s *SQLStore) matchEntityAliases(ctx context.Context, textLower string, byID map[int64]*MatchedEntity, matchedSet map[int64]struct{}, excludeSet map[string]struct{}) error {
	excludedIDs := make(map[int64]struct{})
	err := s.queryEachRow(ctx, "entity aliases", `SELECT entity_id, alias FROM entity_aliases`, func(rows *sql.Rows) error {
		var entityID int64
		var alias string
		if err := rows.Scan(&entityID, &alias); err != nil {
			return err
		}
		if _, exists := byID[entityID]; !exists {
			return nil
		}
		aliasLower := strings.ToLower(strings.TrimSpace(alias))
		if containsWordBoundary(textLower, aliasLower) {
			if _, excluded := excludeSet[aliasLower]; excluded {
				excludedIDs[entityID] = struct{}{}
				return nil
			}
			matchedSet[entityID] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for id := range excludedIDs {
		delete(matchedSet, id)
	}
	return nil
}

func (s *SQLStore) attachMatchedEdges(ctx context.Context, matchedIDs []int64, matchedSet map[int64]struct{}, byID map[int64]*MatchedEntity) error {
	edgeQuery := `SELECT ee.id, ee.source_entity_id, ee.target_entity_id, src.canonical_name, dst.canonical_name, ee.relation, ee.notes, ee.updated_at
		FROM entity_edges ee
		JOIN entities src ON src.id = ee.source_entity_id
		JOIN entities dst ON dst.id = ee.target_entity_id
		WHERE ee.source_entity_id = ANY($1) OR ee.target_entity_id = ANY($1)
		ORDER BY ee.updated_at DESC, ee.id ASC`
	return s.queryEachRow(ctx, "entity edges", edgeQuery, func(rows *sql.Rows) error {
		var e EntityEdge
		var updatedAt FactTime
		if err := rows.Scan(&e.ID, &e.SourceEntityID, &e.TargetEntityID, &e.SourceName, &e.TargetName, &e.Relation, &e.Notes, &updatedAt); err != nil {
			return err
		}
		e.UpdatedAt = updatedAt.Time
		if _, ok := matchedSet[e.SourceEntityID]; ok {
			byID[e.SourceEntityID].Edges = append(byID[e.SourceEntityID].Edges, e)
		}
		if e.TargetEntityID != e.SourceEntityID {
			if _, ok := matchedSet[e.TargetEntityID]; ok {
				byID[e.TargetEntityID].Edges = append(byID[e.TargetEntityID].Edges, e)
			}
		}
		return nil
	}, matchedIDs)
}

func (s *SQLStore) attachMatchedFacts(ctx context.Context, matchedIDs []int64, byID map[int64]*MatchedEntity, maxFacts int, queryEmbedding []float32) error {
	hasQueryEmbedding := len(queryEmbedding) == ExpectedEmbeddingDim
	factQuery := `WITH ranked AS (
		SELECT id, entity_id, fact_id, fact_text, source_thread_id, created_at, updated_at,
		       ROW_NUMBER() OVER (PARTITION BY entity_id ORDER BY updated_at DESC, id DESC) AS rn
		FROM entity_facts WHERE entity_id = ANY($1)
	)
	SELECT id, entity_id, fact_id, fact_text, source_thread_id, created_at, updated_at, FALSE, NULL::float8
	FROM ranked WHERE rn <= $2 ORDER BY entity_id ASC, rn ASC`
	args := []any{matchedIDs, maxFacts}
	if hasQueryEmbedding {
		factQuery = `WITH scored AS (
			SELECT id, entity_id, fact_id, fact_text, source_thread_id, created_at, updated_at,
			       (embedding IS NOT NULL) AS has_embedding,
			       CASE WHEN embedding IS NOT NULL THEN (0.85 * GREATEST(0.0, (1.0 - (embedding <=> $3))::float8) + 0.15 * POWER(1.0 + GREATEST(0.0, EXTRACT(EPOCH FROM (NOW() - updated_at)) / 86400.0) / 30.0, -0.35)) END AS fact_score
			FROM entity_facts WHERE entity_id = ANY($1)
		), ranked AS (
			SELECT id, entity_id, fact_id, fact_text, source_thread_id, created_at, updated_at, has_embedding, fact_score,
			       ROW_NUMBER() OVER (PARTITION BY entity_id ORDER BY (CASE WHEN has_embedding THEN 0 ELSE 1 END) ASC, fact_score DESC NULLS LAST, updated_at DESC, id DESC) AS rn
			FROM scored
		)
		SELECT id, entity_id, fact_id, fact_text, source_thread_id, created_at, updated_at, has_embedding, fact_score
		FROM ranked WHERE rn <= $2 ORDER BY entity_id ASC, rn ASC`
		args = []any{matchedIDs, maxFacts, pgvector.NewVector(queryEmbedding)}
	}
	embeddedScores := make(map[int64][]float64)
	err := s.queryEachRow(ctx, "entity facts", factQuery, func(rows *sql.Rows) error {
		var ef EntityFact
		var fid sql.NullInt64
		var createdAt, updatedAt FactTime
		var hasEmbedding bool
		var factScore sql.NullFloat64
		if err := rows.Scan(&ef.ID, &ef.EntityID, &fid, &ef.FactText, &ef.SourceThreadID, &createdAt, &updatedAt, &hasEmbedding, &factScore); err != nil {
			return err
		}
		if fid.Valid {
			v := fid.Int64
			ef.FactID = &v
		}
		ef.CreatedAt, ef.UpdatedAt = createdAt.Time, updatedAt.Time
		if m, ok := byID[ef.EntityID]; ok {
			ef.EntityName = m.CanonicalName
			m.Facts = append(m.Facts, ef)
			if hasQueryEmbedding && hasEmbedding && factScore.Valid && len(embeddedScores[ef.EntityID]) < 2 {
				embeddedScores[ef.EntityID] = append(embeddedScores[ef.EntityID], factScore.Float64)
			}
		}
		return nil
	}, args...)
	if err != nil {
		return err
	}
	for entityID, scores := range embeddedScores {
		m := byID[entityID]
		m.HasEmbeddedFacts = true
		m.FactRelevanceScore = scores[0]
		if len(scores) >= 2 {
			m.FactRelevanceScore = (scores[0] + scores[1]) / 2.0
		}
	}
	return nil
}

func sortMatchedEntitiesByRelevance(entities []MatchedEntity, hasQueryEmbedding bool) {
	if len(entities) <= 1 {
		return
	}
	var maxLogCloseness float64
	if hasQueryEmbedding {
		for _, e := range entities {
			maxLogCloseness = max(maxLogCloseness, math.Log1p(max(0, e.ClosenessScore)))
		}
	}
	score := func(e MatchedEntity) float64 {
		lc := math.Log1p(max(0, e.ClosenessScore))
		if !hasQueryEmbedding {
			return lc
		}
		closenessNorm := 0.0
		if maxLogCloseness > 0 {
			closenessNorm = lc / maxLogCloseness
		}
		semantic := entityRelevanceSparseFloor
		if e.HasEmbeddedFacts {
			semantic = e.FactRelevanceScore
		}
		return entityRelevanceSemanticWeight*semantic + entityRelevanceClosenessWeight*closenessNorm
	}
	slices.SortStableFunc(entities, func(a, b MatchedEntity) int {
		if c := cmp.Compare(score(b), score(a)); c != 0 {
			return c
		}
		if c := cmp.Compare(b.LastMentionedAt.UnixNano(), a.LastMentionedAt.UnixNano()); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

func sortMatchedEntitiesByCloseness(entities []MatchedEntity) {
	slices.SortStableFunc(entities, func(a, b MatchedEntity) int {
		if c := cmp.Compare(b.ClosenessScore, a.ClosenessScore); c != 0 {
			return c
		}
		if c := cmp.Compare(b.LastMentionedAt.UnixNano(), a.LastMentionedAt.UnixNano()); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

// ListEntitiesForConsolidation returns entities with aliases and edge/fact counts ordered by closeness.
func (s *SQLStore) ListEntitiesForConsolidation(ctx context.Context) ([]EntityConsolidationItem, error) {
	queryCtx, cancel := withTimeout(ctx, 10*time.Second)
	defer cancel()

	const entityQuery = `SELECT e.id, e.canonical_name, e.kind, e.summary, e.closeness_score, e.last_mentioned_at,
		(SELECT COUNT(*) FROM entity_edges ee WHERE ee.source_entity_id = e.id OR ee.target_entity_id = e.id) AS edge_count,
		(SELECT COUNT(*) FROM entity_facts ef WHERE ef.entity_id = e.id) AS fact_count,
		COALESCE((SELECT string_agg(ea.alias, E'\x1f' ORDER BY ea.alias ASC) FROM entity_aliases ea WHERE ea.entity_id = e.id), '') AS aliases_joined,
		GREATEST(e.updated_at, COALESCE((SELECT MAX(ea.created_at) FROM entity_aliases ea WHERE ea.entity_id = e.id), e.updated_at)) AS updated_at
		FROM entities e
		ORDER BY e.closeness_score DESC, e.last_mentioned_at DESC, e.id ASC`

	items := make([]EntityConsolidationItem, 0)
	if err := s.queryEachRow(queryCtx, "entities for consolidation", entityQuery, func(rows *sql.Rows) error {
		var item EntityConsolidationItem
		var lastMentioned, updatedAt FactTime
		var aliasesJoined string
		if err := rows.Scan(
			&item.ID, &item.CanonicalName, &item.Kind, &item.Summary,
			&item.ClosenessScore, &lastMentioned, &item.EdgeCount, &item.FactCount, &aliasesJoined, &updatedAt,
		); err != nil {
			return err
		}
		item.LastMentionedAt = lastMentioned.Time
		item.UpdatedAt = updatedAt.Time
		if aliasesJoined != "" {
			item.Aliases = strings.Split(aliasesJoined, "\x1f")
		} else {
			item.Aliases = []string{}
		}
		items = append(items, item)
		return nil
	}); err != nil {
		return nil, err
	}

	return items, nil
}

// MergeDuplicateEntities transactionally merges dropID into keepID, reassigning aliases, edges, and facts.
func (s *SQLStore) MergeDuplicateEntities(ctx context.Context, keepID, dropID int64) error {
	if err := s.checkDB(); err != nil {
		return err
	}
	if keepID <= 0 || dropID <= 0 {
		return oops.In(errDomain).Errorf("keep_id and drop_id must be positive")
	}
	if keepID == dropID {
		return oops.In(errDomain).Errorf("keep_id and drop_id must be distinct")
	}

	queryCtx, cancel := withTimeout(ctx, 10*time.Second)
	defer cancel()

	var tx *sql.Tx
	execDB := s.db
	if db, ok := s.db.(*sql.DB); ok {
		var err error
		tx, err = db.BeginTx(queryCtx, nil)
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to begin merge transaction")
		}
		defer func() {
			if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
				_ = rbErr
			}
		}()
		execDB = tx
	}

	var keepName, dropName, keepSummary, dropSummary string
	var dropCloseness float64
	var dropLastMentioned FactTime
	if err := execDB.QueryRowContext(queryCtx, `SELECT canonical_name, summary FROM entities WHERE id = $1`, keepID).Scan(&keepName, &keepSummary); err != nil {
		return oops.In(errDomain).With("keep_id", keepID).Wrapf(err, "failed to load keep entity")
	}
	if err := execDB.QueryRowContext(queryCtx, `SELECT canonical_name, summary, closeness_score, last_mentioned_at FROM entities WHERE id = $1`, dropID).Scan(&dropName, &dropSummary, &dropCloseness, &dropLastMentioned); err != nil {
		return oops.In(errDomain).With("drop_id", dropID).Wrapf(err, "failed to load drop entity")
	}

	if err := reassignEntityChildren(queryCtx, execDB, keepID, dropID, keepName, dropName); err != nil {
		return err
	}

	// Merge closeness, last_mentioned_at, and fallback summary on keepID.
	mergedSummary := strings.TrimSpace(keepSummary)
	if mergedSummary == "" {
		mergedSummary = strings.TrimSpace(dropSummary)
	}
	if _, err := execDB.ExecContext(queryCtx, `UPDATE entities
		SET summary = $1,
		    closeness_score = closeness_score + $2,
		    last_mentioned_at = GREATEST(last_mentioned_at, $3),
		    updated_at = NOW()
		WHERE id = $4`, mergedSummary, dropCloseness, dropLastMentioned.Time, keepID); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to update kept entity during merge")
	}

	if _, err := execDB.ExecContext(queryCtx, `DELETE FROM entities WHERE id = $1`, dropID); err != nil {
		return oops.In(errDomain).With("drop_id", dropID).Wrapf(err, "failed to delete dropped entity")
	}

	if tx != nil {
		if err := tx.Commit(); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to commit merge transaction")
		}
	}
	return nil
}

func reassignEntityChildren(ctx context.Context, execDB DBTX, keepID, dropID int64, keepName, dropName string) error {
	if _, err := execDB.ExecContext(ctx, `UPDATE entity_aliases SET entity_id = $1 WHERE entity_id = $2`, keepID, dropID); err != nil {
		return oops.In(errDomain).With("keep_id", keepID).With("drop_id", dropID).Wrapf(err, "failed to reassign entity aliases")
	}
	trimmedDrop := strings.TrimSpace(dropName)
	if !isBlockedEntityAlias(trimmedDrop) && !strings.EqualFold(trimmedDrop, strings.TrimSpace(keepName)) {
		if _, err := execDB.ExecContext(ctx, `INSERT INTO entity_aliases (entity_id, alias) VALUES ($1, $2) ON CONFLICT (LOWER(alias)) DO NOTHING`, keepID, trimmedDrop); err != nil {
			return oops.In(errDomain).With("alias", trimmedDrop).Wrapf(err, "failed to preserve dropped canonical name as alias")
		}
	}

	steps := []struct {
		op    string
		query string
	}{
		{
			op:    "remove mutual edges during merge",
			query: `DELETE FROM entity_edges WHERE (source_entity_id = $1 AND target_entity_id = $2) OR (source_entity_id = $2 AND target_entity_id = $1)`,
		},
		{
			op: "deduplicate outgoing edges during merge",
			query: `DELETE FROM entity_edges d
				WHERE d.source_entity_id = $2
				  AND EXISTS (
				      SELECT 1 FROM entity_edges k
				      WHERE k.source_entity_id = $1
				        AND k.target_entity_id = d.target_entity_id
				        AND LOWER(k.relation) = LOWER(d.relation)
				  )`,
		},
		{
			op:    "reassign outgoing edges during merge",
			query: `UPDATE entity_edges SET source_entity_id = $1, updated_at = NOW() WHERE source_entity_id = $2`,
		},
		{
			op: "deduplicate incoming edges during merge",
			query: `DELETE FROM entity_edges d
				WHERE d.target_entity_id = $2
				  AND EXISTS (
				      SELECT 1 FROM entity_edges k
				      WHERE k.target_entity_id = $1
				        AND k.source_entity_id = d.source_entity_id
				        AND LOWER(k.relation) = LOWER(d.relation)
				  )`,
		},
		{
			op:    "reassign incoming edges during merge",
			query: `UPDATE entity_edges SET target_entity_id = $1, updated_at = NOW() WHERE target_entity_id = $2`,
		},
		{
			op: "deduplicate entity facts during merge",
			query: `DELETE FROM entity_facts d
				WHERE d.entity_id = $2
				  AND EXISTS (
				      SELECT 1 FROM entity_facts k
				      WHERE k.entity_id = $1 AND LOWER(k.fact_text) = LOWER(d.fact_text)
				  )`,
		},
		{
			op:    "reassign entity facts during merge",
			query: `UPDATE entity_facts SET entity_id = $1, updated_at = NOW() WHERE entity_id = $2`,
		},
	}

	for _, step := range steps {
		if _, err := execDB.ExecContext(ctx, step.query, keepID, dropID); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to %s", step.op)
		}
	}
	return nil
}

// MergeDuplicateEntityEdges atomically updates notes on keepID and deletes dropIDs from entity_edges.
func (s *SQLStore) MergeDuplicateEntityEdges(ctx context.Context, keepID int64, dropIDs []int64, mergedNotes string) error {
	if err := s.checkDB(); err != nil {
		return err
	}
	if keepID <= 0 {
		return oops.In(errDomain).Errorf("keep_id must be positive")
	}

	seen := make(map[int64]struct{}, len(dropIDs))
	filtered := make([]int64, 0, len(dropIDs))
	for _, id := range dropIDs {
		if id <= 0 || id == keepID {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		filtered = append(filtered, id)
	}
	if len(filtered) == 0 {
		return nil
	}

	queryCtx, cancel := withTimeout(ctx, 10*time.Second)
	defer cancel()

	var tx *sql.Tx
	execDB := s.db
	if db, ok := s.db.(*sql.DB); ok {
		var err error
		tx, err = db.BeginTx(queryCtx, nil)
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to begin edge merge transaction")
		}
		defer func() {
			if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
				_ = rbErr
			}
		}()
		execDB = tx
	}

	if _, err := execDB.ExecContext(queryCtx, `UPDATE entity_edges SET notes = $1, updated_at = NOW() WHERE id = $2`, strings.TrimSpace(mergedNotes), keepID); err != nil {
		return oops.In(errDomain).With("keep_id", keepID).Wrapf(err, "failed to update kept entity edge notes")
	}
	if _, err := execDB.ExecContext(queryCtx, `DELETE FROM entity_edges WHERE id = ANY($1)`, filtered); err != nil {
		return oops.In(errDomain).With("keep_id", keepID).Wrapf(err, "failed to delete duplicate entity edges")
	}

	if tx != nil {
		if err := tx.Commit(); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to commit edge merge transaction")
		}
	}
	return nil
}

// DeleteEntityEdges removes the specified entity_edges rows by ID.
func (s *SQLStore) DeleteEntityEdges(ctx context.Context, edgeIDs []int64) error {
	if err := s.checkDB(); err != nil {
		return err
	}

	seen := make(map[int64]struct{}, len(edgeIDs))
	filtered := make([]int64, 0, len(edgeIDs))
	for _, id := range edgeIDs {
		if id <= 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		filtered = append(filtered, id)
	}
	if len(filtered) == 0 {
		return nil
	}

	queryCtx, cancel := withTimeout(ctx, 10*time.Second)
	defer cancel()

	if _, err := s.db.ExecContext(queryCtx, `DELETE FROM entity_edges WHERE id = ANY($1)`, filtered); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to delete entity edges")
	}
	return nil
}

// DeleteEntityAlias removes a specific alias from an entity.
func (s *SQLStore) DeleteEntityAlias(ctx context.Context, entityID int64, alias string) error {
	if err := s.checkDB(); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(alias)
	if entityID <= 0 || trimmed == "" {
		return oops.In(errDomain).Errorf("entity_id must be positive and alias must be non-empty")
	}
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	if _, err := s.db.ExecContext(queryCtx, `DELETE FROM entity_aliases WHERE entity_id = $1 AND LOWER(alias) = LOWER($2)`, entityID, trimmed); err != nil {
		return oops.In(errDomain).With("entity_id", entityID).With("alias", trimmed).Wrapf(err, "failed to delete entity alias")
	}
	return nil
}

type edgeDedupKey struct {
	otherID  int64
	relation string
}

func edgeOtherEntityID(entID int64, e EntityEdge) int64 {
	if e.SourceEntityID == entID {
		return e.TargetEntityID
	}
	return e.SourceEntityID
}

func compareEdgeRecency(a, b EntityEdge) int {
	if c := b.UpdatedAt.Compare(a.UpdatedAt); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}

func selectMatchedEdges(entID int64, edges []EntityEdge, matchedIDs map[int64]struct{}) []EntityEdge {
	bestByKey := make(map[edgeDedupKey]EntityEdge, len(edges))
	for _, e := range edges {
		key := edgeDedupKey{
			otherID:  edgeOtherEntityID(entID, e),
			relation: normalizeRelation(e.Relation),
		}
		if prev, exists := bestByKey[key]; !exists || compareEdgeRecency(e, prev) < 0 {
			bestByKey[key] = e
		}
	}
	deduped := make([]EntityEdge, 0, len(bestByKey))
	for _, e := range bestByKey {
		deduped = append(deduped, e)
	}
	slices.SortFunc(deduped, func(a, b EntityEdge) int {
		_, aMatched := matchedIDs[edgeOtherEntityID(entID, a)]
		_, bMatched := matchedIDs[edgeOtherEntityID(entID, b)]
		if aMatched != bMatched {
			if aMatched {
				return -1
			}
			return 1
		}
		return compareEdgeRecency(a, b)
	})
	if len(deduped) > maxEdgesPerEntityMatch {
		deduped = deduped[:maxEdgesPerEntityMatch]
	}
	return deduped
}

func truncateEdgeNotes(notes string) string {
	trimmed := strings.TrimSpace(notes)
	if utf8.RuneCountInString(trimmed) <= maxEdgeNotesRunes {
		return trimmed
	}
	runes := []rune(trimmed)
	return string(runes[:maxEdgeNotesRunes-3]) + "..."
}

// FormatRelationshipContext renders matched entities into a compact block ready for <RELATIONSHIP_CONTEXT> injection.
// It preserves caller-provided order and caps output at maxEntitiesPerRelationshipContext entities and
// maxRelationshipContextChars characters (always rendering at least the first entity when non-empty).
func FormatRelationshipContext(entities []MatchedEntity) string {
	if len(entities) == 0 {
		return ""
	}
	if len(entities) > maxEntitiesPerRelationshipContext {
		entities = entities[:maxEntitiesPerRelationshipContext]
	}
	matchedIDs := make(map[int64]struct{}, len(entities))
	for _, ent := range entities {
		matchedIDs[ent.ID] = struct{}{}
	}
	var b strings.Builder
	for i, ent := range entities {
		var entry strings.Builder
		fmt.Fprintf(&entry, "- %s (%s)", ent.CanonicalName, ent.Kind)
		if s := strings.TrimSpace(ent.Summary); s != "" {
			entry.WriteString(": " + s)
		}
		if len(ent.Edges) > 0 {
			edges := selectMatchedEdges(ent.ID, ent.Edges, matchedIDs)
			parts := make([]string, 0, len(edges))
			for _, e := range edges {
				rel := fmt.Sprintf("%s -> %s (%s)", e.SourceName, ent.CanonicalName, e.Relation)
				if e.SourceEntityID == ent.ID {
					rel = fmt.Sprintf("%s -> %s", e.Relation, e.TargetName)
				}
				if notes := truncateEdgeNotes(e.Notes); notes != "" {
					rel += " [" + notes + "]"
				}
				parts = append(parts, rel)
			}
			entry.WriteString("\n  Relations: " + strings.Join(parts, "; "))
		}
		if len(ent.Facts) > 0 {
			parts := make([]string, 0, len(ent.Facts))
			for _, f := range ent.Facts {
				parts = append(parts, f.FactText)
			}
			entry.WriteString("\n  Facts: " + strings.Join(parts, "; "))
		}
		if i > 0 && b.Len()+1+entry.Len() > maxRelationshipContextChars {
			break
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(entry.String())
	}
	return b.String()
}
